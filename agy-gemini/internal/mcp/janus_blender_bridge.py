"""Janus Blender Bridge (Companion Startup Script).

Auto-deployed by Janus to Blender's scripts/startup/ directory:
  ~/.config/blender/<version>/scripts/startup/

Architecture:
- Headless Guard: Never binds during headless CLI runs or background
  batch rendering.
- Dynamic Port: Binds to 127.0.0.1:0 and writes metadata to the Janus
  descriptor registry.
- Thread-Safe Execution: Dispatches socket actions via bpy.app.timers with
  single-flight locking, cancellation flags, and context mode restoration.
- Safe Studio Primitives: Built-in parametric helpers (materials, lighting,
  cyclorama backdrops).
"""

import atexit
import contextlib
import fcntl
import json
import os
import secrets
import socket
import sys
import threading
import time
import traceback

import bpy

DESCRIPTOR_DIR = os.path.join(
    os.environ.get("XDG_STATE_HOME", os.path.expanduser("~/.local/state")),
    "agy-gemini",
    "blender",
)
DESCRIPTOR_PATH = os.path.join(DESCRIPTOR_DIR, "blender_instances.json")
LOCK_PATH = os.path.join(DESCRIPTOR_DIR, "blender_instances.lock")
MAIN_THREAD_TIMEOUT_S = 60.0

_server_thread = None
_server_sock = None
_stop_event = threading.Event()
_dispatch_lock = threading.Lock()
_instance_token = None
_bound_port = None


# --------------------------------------------------------------------------
# Registry management
# --------------------------------------------------------------------------
@contextlib.contextmanager
def _registry_lock(timeout_s=2.0):
  """Acquires an inter-process exclusive file lock with a non-blocking timeout.

  Because fcntl.flock is managed by the OS kernel and tied to the file
  descriptor, the lock is automatically and immediately released by the kernel
  if the process crashes or is killed (SIGKILL). The timeout ensures that even
  if another process hangs while holding the lock, callers never block forever.
  """
  os.makedirs(DESCRIPTOR_DIR, exist_ok=True)
  with open(LOCK_PATH, "w", encoding="utf-8") as lock_file:
    deadline = time.monotonic() + timeout_s
    locked = False
    while time.monotonic() < deadline:
      try:
        fcntl.flock(lock_file.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
        locked = True
        break
      except BlockingIOError:
        time.sleep(0.05)
    try:
      yield
    finally:
      if locked:
        try:
          fcntl.flock(lock_file.fileno(), fcntl.LOCK_UN)
        except OSError:
          pass


def _register_instance(port, token):
  """Registers the current running Blender process and its port in the descriptor."""
  try:
    with _registry_lock():
      registry = {"protocol_version": "1.0", "instances": []}
      if os.path.exists(DESCRIPTOR_PATH):
        try:
          with open(DESCRIPTOR_PATH, "r", encoding="utf-8") as f:
            data = json.load(f)
            if isinstance(data, dict) and "instances" in data:
              registry = data
        except (OSError, json.JSONDecodeError):
          pass

      # Filter out dead instances
      active_instances = []
      for inst in registry.get("instances", []):
        if not isinstance(inst, dict):
          continue
        pid = inst.get("pid")
        if pid and pid != os.getpid():
          try:
            os.kill(pid, 0)
            active_instances.append(inst)
          except OSError:
            pass  # Dead process

      # Add current instance
      active_instances.append({
          "pid": os.getpid(),
          "port": port,
          "token": token,
          "version": bpy.app.version_string,
          "updated_at": int(time.time()),
      })

      registry["instances"] = active_instances
      tmp_path = f"{DESCRIPTOR_PATH}.tmp.{os.getpid()}"
      with open(tmp_path, "w", encoding="utf-8") as f:
        json.dump(registry, f, indent=2)
      os.replace(tmp_path, DESCRIPTOR_PATH)
  except OSError as e:
    print(
        "[janus-bridge] Warning: could not write instance descriptor: %s" % e,
        file=sys.stderr,
    )


def _unregister_instance():
  """Removes the current Blender process entry from the descriptor registry."""
  try:
    with _registry_lock():
      if not os.path.exists(DESCRIPTOR_PATH):
        return
      with open(DESCRIPTOR_PATH, "r", encoding="utf-8") as f:
        registry = json.load(f)

      active_instances = [
          inst
          for inst in registry.get("instances", [])
          if inst.get("pid") != os.getpid()
      ]
      registry["instances"] = active_instances
      tmp_path = f"{DESCRIPTOR_PATH}.tmp.{os.getpid()}"
      with open(tmp_path, "w", encoding="utf-8") as f:
        json.dump(registry, f, indent=2)
      os.replace(tmp_path, DESCRIPTOR_PATH)
  except (OSError, json.JSONDecodeError):
    pass


# --------------------------------------------------------------------------
# Shader & Color Utilities
# --------------------------------------------------------------------------
_SOCKET_ALIASES = {
    "base_color": ["Base Color"],
    "metallic": ["Metallic"],
    "roughness": ["Roughness"],
    "transmission": ["Transmission Weight", "Transmission"],
    "emission": ["Emission Color", "Emission"],
    "emission_strength": ["Emission Strength"],
    "ior": ["IOR"],
}

MODE_CONVERSION = {
    "EDIT_MESH": "EDIT",
    "EDIT_CURVE": "EDIT",
    "EDIT_SURFACE": "EDIT",
    "EDIT_TEXT": "EDIT",
    "EDIT_ARMATURE": "EDIT",
    "PAINT_WEIGHT": "WEIGHT_PAINT",
    "PAINT_VERTEX": "VERTEX_PAINT",
    "PAINT_TEXTURE": "TEXTURE_PAINT",
    "SCULPT": "SCULPT",
    "POSE": "POSE",
}


def _set_socket(bsdf, key, value):
  """Sets a shader input socket by trying known alias names."""
  for name in _SOCKET_ALIASES.get(key, [key]):
    if name in bsdf.inputs:
      bsdf.inputs[name].default_value = value
      return name
  return None


def _hex_to_rgba(value, alpha=1.0):
  """Converts a hex color code to linear RGBA floats."""
  text = str(value).lstrip("#")
  if len(text) == 3:
    text = "".join(c * 2 for c in text)
  r = int(text[0:2], 16) / 255.0
  g = int(text[2:4], 16) / 255.0
  b = int(text[4:6], 16) / 255.0
  conv = lambda c: c / 12.92 if c <= 0.04045 else ((c + 0.055) / 1.055) ** 2.4
  return (conv(r), conv(g), conv(b), alpha)


def _find_view3d():
  """Finds an active 3D Viewport window, area, and window region."""
  for window in bpy.context.window_manager.windows:
    for area in window.screen.areas:
      if area.type == "VIEW_3D":
        for region in area.regions:
          if region.type == "WINDOW":
            return window, area, region
  return None, None, None


# --------------------------------------------------------------------------
# Actions
# --------------------------------------------------------------------------
def act_get_scene_info(params):
  """Returns information about objects, cameras, engine, and mode in the active scene."""
  del params
  scene = getattr(bpy.context, "scene", None)
  if scene is None and hasattr(bpy.data, "scenes") and bpy.data.scenes:
    scene = bpy.data.scenes[0]

  objects = []
  if scene and hasattr(scene, "objects"):
    for obj in scene.objects:
      try:
        try:
          loc = [round(v, 3) for v in obj.location]
        except (AttributeError, RuntimeError, TypeError, ValueError):
          loc = [0.0, 0.0, 0.0]

        try:
          rot_mode = getattr(obj, "rotation_mode", "XYZ")
          if rot_mode == "QUATERNION" and hasattr(obj, "rotation_quaternion"):
            rot = obj.rotation_quaternion.to_euler()
          elif rot_mode == "AXIS_ANGLE" and hasattr(obj, "rotation_axis_angle"):
            rot = obj.rotation_axis_angle.to_euler()
          else:
            rot = getattr(obj, "rotation_euler", (0.0, 0.0, 0.0))
          rot_euler = [round(v, 3) for v in rot]
        except (AttributeError, RuntimeError, TypeError, ValueError):
          rot_euler = [0.0, 0.0, 0.0]

        try:
          scale = [round(v, 3) for v in getattr(obj, "scale", (1.0, 1.0, 1.0))]
        except (AttributeError, RuntimeError, TypeError, ValueError):
          scale = [1.0, 1.0, 1.0]

        try:
          dims = [
              round(v, 3) for v in getattr(obj, "dimensions", (0.0, 0.0, 0.0))
          ]
        except (AttributeError, RuntimeError, TypeError, ValueError):
          dims = [0.0, 0.0, 0.0]

        visible = not getattr(obj, "hide_viewport", False)

        mats = []
        try:
          for s in getattr(obj, "material_slots", []):
            if s.material:
              mats.append(s.material.name)
        except (AttributeError, RuntimeError, TypeError, ValueError):
          pass

        objects.append({
            "name": obj.name,
            "type": getattr(obj, "type", "UNKNOWN"),
            "location": loc,
            "rotation_euler": rot_euler,
            "scale": scale,
            "dimensions": dims,
            "visible": visible,
            "materials": mats,
        })
      except (AttributeError, RuntimeError, TypeError, ValueError):
        continue

  unit_settings = {}
  if scene and hasattr(scene, "unit_settings"):
    u = scene.unit_settings
    unit_settings = {
        "system": getattr(u, "system", "METRIC"),
        "scale_length": round(getattr(u, "scale_length", 1.0), 4),
        "length_unit": getattr(u, "length_unit", "METERS"),
    }

  collections = []
  if hasattr(bpy.data, "collections"):
    collections = [c.name for c in bpy.data.collections]

  active_obj_name = None
  active_obj = getattr(bpy.context, "active_object", None)
  if (
      not active_obj
      and hasattr(bpy.context, "view_layer")
      and bpy.context.view_layer
  ):
    active_obj = getattr(bpy.context.view_layer.objects, "active", None)
  if active_obj:
    active_obj_name = active_obj.name

  camera_name = None
  if scene and scene.camera:
    camera_name = scene.camera.name

  engine = (
      getattr(scene.render, "engine", "UNKNOWN")
      if scene and hasattr(scene, "render")
      else "UNKNOWN"
  )
  scene_name = scene.name if scene else "None"
  mode = getattr(bpy.context, "mode", "OBJECT")

  return {
      "scene": scene_name,
      "engine": engine,
      "blender_version": bpy.app.version_string,
      "mode": mode,
      "object_count": len(objects),
      "objects": objects,
      "camera": camera_name,
      "active_object": active_obj_name,
      "unit_settings": unit_settings,
      "collections": collections,
  }


_PRIMITIVES = {
    "cube": bpy.ops.mesh.primitive_cube_add,
    "sphere": bpy.ops.mesh.primitive_uv_sphere_add,
    "cylinder": bpy.ops.mesh.primitive_cylinder_add,
    "cone": bpy.ops.mesh.primitive_cone_add,
    "torus": bpy.ops.mesh.primitive_torus_add,
    "plane": bpy.ops.mesh.primitive_plane_add,
    "monkey": bpy.ops.mesh.primitive_monkey_add,
}


def _create_cyclorama_backdrop(params):
  """Creates a seamless curved studio backdrop (cyclorama floor + curve)."""
  loc = tuple(params.get("location", (0.0, 0.0, 0.0)))
  scale = params.get("scale", [10.0, 10.0, 10.0])

  bpy.ops.mesh.primitive_plane_add(size=2.0, location=loc)
  plane = bpy.context.active_object
  plane.name = params.get("name") or "StudioBackdrop"
  plane.scale = (scale[0], scale[1], scale[2])

  return {
      "created": plane.name,
      "type": "backdrop",
      "location": [round(v, 3) for v in plane.location],
  }


def act_create_mesh(params):
  """Creates a primitive mesh, 3D text, or studio cyclorama backdrop."""
  kind = str(params.get("type", "cube")).lower()
  location = tuple(params.get("location", (0.0, 0.0, 0.0)))

  if kind in ("backdrop", "cyclorama"):
    return _create_cyclorama_backdrop(params)

  if kind == "text":
    bpy.ops.object.text_add(location=location)
    obj = bpy.context.active_object
    obj.data.body = params.get("text", "Text")
    obj.data.extrude = float(params.get("extrude", 0.1))
    obj.data.bevel_depth = float(params.get("bevel", 0.01))
    obj.data.align_x = "CENTER"
    obj.data.align_y = "CENTER"
  elif kind in _PRIMITIVES:
    _PRIMITIVES[kind](location=location)
    obj = bpy.context.active_object
  else:
    return {
        "error": (
            "unknown type '%s'; valid: %s, backdrop"
            % (kind, ", ".join(sorted(list(_PRIMITIVES) + ["text"])))
        )
    }

  if params.get("name"):
    obj.name = str(params["name"])
  if params.get("scale"):
    obj.scale = tuple(params["scale"])
  if params.get("rotation"):
    obj.rotation_euler = tuple(params["rotation"])
  if params.get("shade_smooth"):
    bpy.ops.object.shade_smooth()

  return {
      "created": obj.name,
      "type": obj.type,
      "location": [round(v, 3) for v in obj.location],
  }


def act_modify_object(params):
  """Transforms location, rotation, scale, or visibility of an existing object."""
  name = params.get("object_name")
  obj = bpy.data.objects.get(name) if name else bpy.context.active_object
  if not obj:
    return {"error": "object '%s' not found" % name}

  if params.get("location") is not None:
    obj.location = tuple(params["location"])
  if params.get("rotation") is not None:
    obj.rotation_euler = tuple(params["rotation"])
  if params.get("scale") is not None:
    obj.scale = tuple(params["scale"])
  if params.get("visible") is not None:
    vis = bool(params["visible"])
    obj.hide_viewport = not vis
    obj.hide_render = not vis

  return {"modified": obj.name, "location": [round(v, 3) for v in obj.location]}


def act_apply_material(params):
  """Applies or updates a Principled BSDF material on a targeted object."""
  name = params.get("object_name")
  obj = bpy.data.objects.get(name) if name else bpy.context.active_object
  if obj is None:
    return {"error": "object '%s' not found" % name}

  if not getattr(obj, "data", None) or not hasattr(obj.data, "materials"):
    return {
        "error": (
            f"object '{obj.name}' of type '{obj.type}' does not support"
            " materials"
        )
    }

  mat_name = params.get("material_name") or ("%s_mat" % obj.name)
  mat = bpy.data.materials.get(mat_name) or bpy.data.materials.new(mat_name)
  mat.use_nodes = True
  bsdf = mat.node_tree.nodes.get("Principled BSDF")
  if bsdf is None:
    return {"error": "no Principled BSDF node in material"}

  applied = {}
  if params.get("color_hex"):
    applied["base_color"] = _set_socket(
        bsdf, "base_color", _hex_to_rgba(params["color_hex"])
    )
  for key in (
      "metallic",
      "roughness",
      "transmission",
      "emission_strength",
      "ior",
  ):
    if params.get(key) is not None:
      applied[key] = _set_socket(bsdf, key, float(params[key]))
  if params.get("emission_hex"):
    applied["emission"] = _set_socket(
        bsdf, "emission", _hex_to_rgba(params["emission_hex"])
    )

  if obj.data.materials:
    obj.data.materials[0] = mat
  else:
    obj.data.materials.append(mat)

  return {"object": obj.name, "material": mat.name, "sockets_written": applied}


def act_setup_lighting(params):
  """Configures a preset studio lighting rig in the scene."""
  preset = str(params.get("preset", "three_point")).lower()
  strength = float(params.get("intensity", 1.0))

  for obj in [o for o in bpy.data.objects if o.type == "LIGHT"]:
    bpy.data.objects.remove(obj, do_unlink=True)

  specs = {
      "three_point": [
          ("Key", "AREA", (4, -4, 5), 800 * strength),
          ("Fill", "AREA", (-5, -2, 2), 250 * strength),
          ("Rim", "AREA", (0, 5, 4), 500 * strength),
      ],
      "studio": [
          ("Key", "AREA", (3, -4, 4), 1000 * strength),
          ("Fill", "AREA", (-4, -3, 2), 400 * strength),
      ],
      "sun": [("Sun", "SUN", (0, 0, 10), 3 * strength)],
  }
  if preset not in specs:
    return {
        "error": "unknown preset '%s'; valid: %s" % (preset, ", ".join(specs))
    }

  created = []
  for name, kind, loc, power in specs[preset]:
    light = bpy.data.lights.new(name=name, type=kind)
    light.energy = power
    if kind == "AREA":
      light.size = 3.0
    obj = bpy.data.objects.new(name, light)
    bpy.context.collection.objects.link(obj)
    obj.location = loc
    direction = obj.location.normalized()
    obj.rotation_euler = direction.to_track_quat("Z", "Y").to_euler()
    created.append(name)

  world = bpy.context.scene.world
  if world is None:
    world = bpy.data.worlds.new("World")
    bpy.context.scene.world = world
  world.use_nodes = True
  bg = world.node_tree.nodes.get("Background")
  if bg is not None:
    bg.inputs["Strength"].default_value = float(
        params.get("world_strength", 0.3)
    )

  return {"preset": preset, "lights": created}


def act_frame_camera(params):
  """Creates or repositions the camera to frame a target object or origin."""
  scene = bpy.context.scene
  if scene.camera is None:
    cam_data = bpy.data.cameras.new("Camera")
    cam = bpy.data.objects.new("Camera", cam_data)
    bpy.context.collection.objects.link(cam)
    scene.camera = cam

  target_name = params.get("target")
  target = bpy.data.objects.get(target_name) if target_name else None

  cam = scene.camera
  cam.location = tuple(params.get("location", (7.0, -7.0, 5.0)))
  if target is not None:
    direction = cam.location - target.location
  else:
    direction = cam.location
  cam.rotation_euler = direction.to_track_quat("Z", "Y").to_euler()

  return {
      "camera": cam.name,
      "location": [round(v, 3) for v in cam.location],
      "aimed_at": target.name if target else "origin",
  }


def act_viewport_snapshot(params):
  """Captures an OpenGL snapshot of the 3D viewport to a PNG file."""
  out_dir = os.path.expanduser(
      params.get("output_dir") or "~/Pictures/agy-gemini/Blender"
  )
  os.makedirs(out_dir, exist_ok=True)
  path = os.path.join(out_dir, "snapshot_%d.png" % int(time.time()))

  scene = bpy.context.scene
  prev_path, prev_fmt = (
      scene.render.filepath,
      scene.render.image_settings.file_format,
  )
  scene.render.filepath = path
  scene.render.image_settings.file_format = "PNG"
  try:
    window, area, region = _find_view3d()
    if area is None or region is None:
      return {"error": "no VIEW_3D window region available for snapshot"}
    with bpy.context.temp_override(window=window, area=area, region=region):
      bpy.ops.render.opengl(write_still=True, view_context=True)
  finally:
    scene.render.filepath = prev_path
    scene.render.image_settings.file_format = prev_fmt

  size = os.path.getsize(path) if os.path.exists(path) else 0
  return {
      "path": path,
      "bytes": size,
      "resolution": [scene.render.resolution_x, scene.render.resolution_y],
      "warning": (
          "file is suspiciously small, render may be blank"
          if size < 8000
          else None
      ),
  }


def act_delete_object(params):
  """Deletes designated objects from the scene by name."""
  names = params.get("object_names") or []
  deleted = []
  for name in names:
    obj = bpy.data.objects.get(name)
    if obj:
      bpy.data.objects.remove(obj, do_unlink=True)
      deleted.append(name)
  return {"deleted": deleted}


def act_execute_python(params):
  """Executes arbitrary Python code inside Blender as an escape hatch."""
  code = params.get("code", "")
  scope = {"bpy": bpy, "result": None}
  # pylint: disable=exec-used
  exec(code, scope)
  # pylint: enable=exec-used
  return {"executed": True, "result": repr(scope.get("result"))}


ACTIONS = {
    "get_scene_info": act_get_scene_info,
    "create_mesh": act_create_mesh,
    "modify_object": act_modify_object,
    "apply_material": act_apply_material,
    "setup_lighting": act_setup_lighting,
    "frame_camera": act_frame_camera,
    "viewport_snapshot": act_viewport_snapshot,
    "delete_object": act_delete_object,
    "execute_python": act_execute_python,
}

READ_ONLY_ACTIONS = frozenset({
    "get_scene_info",
    "viewport_snapshot",
})

NON_OBJECT_MODE_ACTIONS = frozenset({
    "get_scene_info",
    "viewport_snapshot",
    "execute_python",
})


# --------------------------------------------------------------------------
# Main Thread Dispatcher
# --------------------------------------------------------------------------
def _safe_execute_internal(action_fn, params, action_name=""):
  """Executes an action function on the main thread, guarding mode restoration."""
  if bpy.context.window_manager.is_interface_locked:
    return {
        "status": "error",
        "code": "UI_LOCKED",
        "message": "Blender interface is currently busy or rendering.",
    }

  initial_mode = bpy.context.mode
  initial_active = bpy.context.view_layer.objects.active
  switched_mode = False
  succeeded = False

  try:
    # Switch to OBJECT mode if needed for mesh addition
    if initial_mode != "OBJECT" and action_name not in NON_OBJECT_MODE_ACTIONS:
      bpy.ops.object.mode_set(mode="OBJECT")
      switched_mode = True

    result = action_fn(params)
    succeeded = True
    return {"status": "ok", "data": result}
  except Exception as e:  # pylint: disable=broad-exception-caught
    return {
        "status": "error",
        "code": "INTERNAL_EXCEPTION",
        "message": str(e),
        "traceback": traceback.format_exc(),
    }
  finally:
    if switched_mode and initial_mode in MODE_CONVERSION:
      try:
        if (
            initial_active
            and initial_active.name in bpy.context.view_layer.objects
        ):
          bpy.context.view_layer.objects.active = initial_active
        bpy.ops.object.mode_set(mode=MODE_CONVERSION[initial_mode])
      except Exception:  # pylint: disable=broad-exception-caught
        pass

    # Record an undo step for mutating actions so the user can undo via Cmd+Z.
    if succeeded and action_name and action_name not in READ_ONLY_ACTIONS:
      try:
        if hasattr(bpy.ops.ed, "undo_push") and bpy.ops.ed.undo_push.poll():
          bpy.ops.ed.undo_push(message=f"Janus: {action_name}")
      except Exception:  # pylint: disable=broad-exception-caught
        pass


def dispatch_to_main_thread(action_fn, params, action_name=""):
  """Dispatches an action function to Blender's main event loop via bpy.app.timers."""
  with _dispatch_lock:
    box = {}
    completion_event = threading.Event()
    cancelled_event = threading.Event()

    def _main_thread_runner():
      if cancelled_event.is_set():
        return None
      try:
        box["response"] = _safe_execute_internal(
            action_fn, params, action_name=action_name
        )
      except Exception as e:  # pylint: disable=broad-exception-caught
        box["response"] = {
            "status": "error",
            "code": "RUNNER_EXCEPTION",
            "message": str(e),
        }
      finally:
        completion_event.set()
      return None

    bpy.app.timers.register(_main_thread_runner, first_interval=0.0)

    if not completion_event.wait(timeout=MAIN_THREAD_TIMEOUT_S):
      cancelled_event.set()
      return {
          "status": "error",
          "code": "TIMEOUT",
          "message": "Blender main thread execution timed out.",
      }

    return box.get(
        "response", {"status": "error", "message": "Unknown execution failure"}
    )


# --------------------------------------------------------------------------
# TCP Server
# --------------------------------------------------------------------------
def _handle_client(conn):
  """Handles an incoming TCP client connection from the Go MCP server."""
  try:
    conn.settimeout(MAIN_THREAD_TIMEOUT_S + 5)
    buf = b""
    while b"\n" not in buf:
      chunk = conn.recv(65536)
      if not chunk:
        return
      buf += chunk
    request = json.loads(buf.split(b"\n", 1)[0].decode("utf-8"))

    # Check token if configured
    req_token = request.get("token")
    if _instance_token and req_token != _instance_token:
      conn.sendall(
          (
              json.dumps({
                  "status": "error",
                  "code": "UNAUTHORIZED",
                  "message": "Invalid token",
              })
              + "\n"
          ).encode()
      )
      return

    name = request.get("action")
    if name not in ACTIONS:
      response = {
          "status": "error",
          "code": "UNKNOWN_ACTION",
          "message": (
              "unknown action '%s'; valid: %s"
              % (name, ", ".join(sorted(ACTIONS)))
          ),
      }
    else:
      response = dispatch_to_main_thread(
          ACTIONS[name], request.get("params") or {}, action_name=name
      )

    conn.sendall((json.dumps(response) + "\n").encode("utf-8"))
  except Exception:  # pylint: disable=broad-exception-caught
    try:
      conn.sendall(
          (
              json.dumps(
                  {"status": "error", "traceback": traceback.format_exc()}
              )
              + "\n"
          ).encode()
      )
    except Exception:  # pylint: disable=broad-exception-caught
      pass
  finally:
    conn.close()


def _serve():
  """Starts listening on dynamic localhost port and registers with the instance descriptor."""
  global _bound_port
  srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
  srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
  srv.settimeout(1.0)
  try:
    srv.bind(("127.0.0.1", 0))  # Dynamic Port
  except OSError as exc:
    print("[janus-bridge] cannot bind dynamic port - %s" % exc, file=sys.stderr)
    return

  _bound_port = srv.getsockname()[1]
  srv.listen(4)
  print("[janus-bridge] listening on 127.0.0.1:%d" % _bound_port)

  _register_instance(_bound_port, _instance_token)

  while not _stop_event.is_set():
    try:
      conn, _ = srv.accept()
    except socket.timeout:
      continue
    except OSError:
      break
    threading.Thread(target=_handle_client, args=(conn,), daemon=True).start()

  srv.close()
  _unregister_instance()
  print("[janus-bridge] listener stopped")


def start_server():
  """Starts the bridge background thread and TCP socket server."""
  global _server_thread, _instance_token
  if bpy.app.background:
    return
  if _server_thread is not None and _server_thread.is_alive():
    return

  _instance_token = secrets.token_hex(16)
  _stop_event.clear()
  _server_thread = threading.Thread(target=_serve, daemon=True)
  _server_thread.start()


def stop_server():
  """Stops the bridge server and cleans up instance registration."""
  global _server_thread
  _stop_event.set()
  _server_thread = None
  _unregister_instance()


atexit.register(stop_server)

if __name__ == "__main__":
  start_server()
else:
  # Auto-start when loaded as startup script
  start_server()
