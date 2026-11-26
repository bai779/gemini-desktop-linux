// agy-gemini: 用 Gemini Desktop 的身份在 Linux 上驱动 agy（HostBridgeService 宿主 + agy --hub 启动器）。
package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	authEndpoint  = "https://accounts.google.com/o/oauth2/auth"
	tokenEndpoint = "https://www.googleapis.com/oauth2/v4/token"
	redirectPath  = "/callback"
	// Gemini Desktop 主登录 OAuth client（secret 从 Gemini.app 静态还原，见 docs/agy-gemini-devlog.md）。
	defClientID   = "839509190550-l232s7lupkp6f57818eshd7u4sl4920h.apps.googleusercontent.com"
	defRedirect   = "http://127.0.0.1/callback"
	defaultScopes = "openid " +
		"https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile " +
		"https://www.googleapis.com/auth/gemini https://www.googleapis.com/auth/cloud-platform " +
		"https://www.googleapis.com/auth/cclog https://www.googleapis.com/auth/aicode " +
		"https://www.googleapis.com/auth/experimentsandconfigs"
)

var desktopSecretEnc = []byte{
	0x1d, 0x15, 0x19, 0x09, 0x0a, 0x02, 0x77, 0x39, 0x3e, 0x3f, 0x38, 0x6a,
	0x1d, 0x19, 0x31, 0x0e, 0x17, 0x16, 0x03, 0x1c, 0x0e, 0x1f, 0x32, 0x11,
	0x1b, 0x69, 0x6b, 0x2a, 0x32, 0x1c, 0x19, 0x18, 0x08, 0x29, 0x34,
}

func xorDecode(b []byte, key byte) string {
	out := make([]byte, len(b))
	for i, v := range b {
		out[i] = v ^ key
	}
	return string(out)
}

func defaultClientSecret() string {
	return xorDecode(desktopSecretEnc, 0x5a)
}

type Config struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	AccessToken  string `json:"access_token"`
	Expiry       int64  `json:"expiry"` // unix 秒
	Scopes       string `json:"scopes,omitempty"`
}

var (
	mu   sync.Mutex
	conf Config
	path string
)

func loadConfig(p string) error {
	path = p
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &conf); err != nil {
		return err
	}
	if conf.Scopes == "" {
		conf.Scopes = defaultScopes
	}
	return nil
}

func saveConfig() error {
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(conf, "", "  ")
	return os.WriteFile(path, b, 0o600)
}

func tokenExpiredWithin(margin time.Duration) bool {
	return conf.AccessToken == "" || time.Now().Add(margin).Unix() >= conf.Expiry
}

func tokenExpired() bool {
	return tokenExpiredWithin(60 * time.Second)
}

func refreshToken() error {
	if conf.RefreshToken == "" || conf.ClientSecret == "" {
		return errors.New("缺少 refresh_token 或 client_secret，无法刷新")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {conf.ClientID},
		"client_secret": {conf.ClientSecret},
		"refresh_token": {conf.RefreshToken},
	}
	resp, err := http.PostForm(tokenEndpoint, form)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("刷新失败 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tr struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(body, &tr); err != nil {
		return err
	}
	mu.Lock()
	conf.AccessToken = tr.AccessToken
	conf.Expiry = time.Now().Unix() + tr.ExpiresIn
	if tr.RefreshToken != "" {
		conf.RefreshToken = tr.RefreshToken
	}
	mu.Unlock()
	return saveConfig()
}

func ensureTokenWithMargin(margin time.Duration) (string, error) {
	mu.Lock()
	ok := !tokenExpiredWithin(margin)
	tok := conf.AccessToken
	mu.Unlock()
	if ok {
		return tok, nil
	}
	if err := refreshToken(); err != nil {
		return "", err
	}
	mu.Lock()
	defer mu.Unlock()
	return conf.AccessToken, nil
}

func ensureToken() (string, error) {
	return ensureTokenWithMargin(60 * time.Second)
}

func ensureLoggedIn() error {
	mu.Lock()
	empty := conf.RefreshToken == "" && conf.AccessToken == ""
	mu.Unlock()
	if empty {
		return cmdLogin(nil)
	}
	return nil
}

// ---- protobuf（手写，够用即可） ----

func pbVarint(n uint64) []byte {
	var b []byte
	for n >= 0x80 {
		b = append(b, byte(n)|0x80)
		n >>= 7
	}
	return append(b, byte(n))
}

func pbBytes(field int, b []byte) []byte {
	return append(append(pbVarint(uint64(field)<<3|2), pbVarint(uint64(len(b)))...), b...)
}

func pbString(field int, s string) []byte { return pbBytes(field, []byte(s)) }

func pbVarintField(field int, v uint64) []byte {
	return append(pbVarint(uint64(field)<<3), pbVarint(v)...)
}

func oauthTokenResponse(access, refresh string, expiry int64) []byte {
	ts := pbVarintField(1, uint64(expiry))
	info := pbString(1, access)
	info = append(info, pbString(2, "Bearer")...)
	if refresh != "" {
		info = append(info, pbString(3, refresh)...)
	}
	info = append(info, pbBytes(4, ts)...)
	info = append(info, pbVarintField(6, 0)...) // is_gcp_tos=false
	return pbBytes(1, info)
}

// ---- host bridge ----

type bridge struct {
	token string
}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/exa.host_bridge_pb.HostBridgeService/")
	if name == r.URL.Path || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+b.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch name {
	case "GetOAuthToken":
		access, err := ensureToken()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			fmt.Fprintf(os.Stderr, "[bridge] GetOAuthToken 失败: %v\n", err)
			return
		}
		fmt.Fprintf(os.Stderr, "[bridge] GetOAuthToken -> %d bytes token\n", len(access))
		w.Header().Set("Content-Type", "application/proto")
		w.Write(oauthTokenResponse(access, conf.RefreshToken, conf.Expiry))
	case "GetUpdateStatus":
		w.Header().Set("Content-Type", "application/proto")
		w.Write(pbBytes(1, nil)) // status{current_version="",latest_version="",update_available=false}
	case "ApplyUpdate":
		w.Header().Set("Content-Type", "application/proto")
		w.Write(pbVarintField(1, 0))
	default:
		http.Error(w, "unknown method", http.StatusNotFound)
	}
}

// ---- 子命令 ----

func buildAuthURL(redir, verifier, state string) string {
	q := url.Values{
		"client_id":             {conf.ClientID},
		"redirect_uri":          {redir},
		"response_type":         {"code"},
		"scope":                 {conf.Scopes},
		"code_challenge":        {challengeOf(verifier)},
		"code_challenge_method": {"S256"},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
	}
	if state != "" {
		q.Set("state", state)
	}
	return authEndpoint + "?" + q.Encode()
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	port := fs.Int("port", 0, "loopback 端口，0 为随机")
	noOpen := fs.Bool("no-open", false, "只打印 URL，不自动打开浏览器")
	redirect := fs.String("redirect", defRedirect, "回调地址；loopback 地址走本地服务器，否则手工粘贴")
	code := fs.String("code", "", "授权后粘贴的 code 或完整回调 URL")
	scopes := fs.String("scopes", "", "覆盖 scope（空则用配置）")
	clientID := fs.String("client-id", "", "覆盖 OAuth client_id")
	clientSecret := fs.String("client-secret", "", "覆盖 OAuth client_secret")
	fs.Parse(args)
	if *scopes != "" {
		conf.Scopes = *scopes
	}
	if *clientID != "" {
		conf.ClientID = *clientID
	}
	if *clientSecret != "" {
		conf.ClientSecret = *clientSecret
	}

	verifier := randB64(32)

	redir := *redirect
	if strings.HasPrefix(redir, "http://127.0.0.1") {
		listenPort := fmt.Sprintf("%d", *port)
		cbPath := redirectPath
		if u, err := url.Parse(redir); err == nil {
			if *port == 0 && u.Port() != "" {
				listenPort = u.Port()
			}
			if u.Path != "" {
				cbPath = u.Path
			}
		}
		ln, err := net.Listen("tcp", "127.0.0.1:"+listenPort)
		if err != nil {
			return err
		}
		defer ln.Close()
		redir = fmt.Sprintf("http://%s%s", ln.Addr().String(), cbPath)
		return loginLoopback(ln, cbPath, redir, verifier, *noOpen)
	}
	return loginPaste(redir, verifier, *noOpen, *code)
}

// loginPaste 用于应用型 redirect（无法本地接收），由用户粘贴回调 URL 或 code。
// 首次调用只打印 URL 并把 verifier 存盘，带 --code 再次调用即可完成换票。
func loginPaste(redir, verifier string, noOpen bool, code string) error {
	if code == "" {
		var st struct{ Verifier, Redirect string }
		if b, err := os.ReadFile(path + ".pending"); err == nil && json.Unmarshal(b, &st) == nil && st.Verifier != "" {
			verifier = st.Verifier
		}
	}
	authURL := buildAuthURL(redir, verifier, "")
	fmt.Println(authURL)
	if code == "" {
		b, _ := json.Marshal(struct{ Verifier, Redirect string }{verifier, redir})
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path+".pending", b, 0o600)
		if !noOpen {
			_ = exec.Command("xdg-open", authURL).Start()
		}
		fmt.Println("浏览器授权后，把回调 URL（或 code）粘贴到此处回车：")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		code = strings.TrimSpace(line)
		if code == "" {
			fmt.Println("稍后用 `agy-gemini login --code '<回调URL>'` 完成登录")
			return nil
		}
	}
	if u, err := url.Parse(code); err == nil && u.Query().Get("code") != "" {
		code = u.Query().Get("code")
	}
	if code == "" {
		return errors.New("没有收到 code")
	}
	if err := exchangeCode(code, redir, verifier); err != nil {
		return err
	}
	_ = os.Remove(path + ".pending")
	return nil
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func loginLoopback(ln net.Listener, cbPath, redir, verifier string, noOpen bool) error {
	state := randB64(16)
	authURL := buildAuthURL(redir, verifier, state)
	fmt.Println(authURL)
	if !noOpen {
		_ = exec.Command("xdg-open", authURL).Start()
	}

	type result struct{ code, err string }
	ch := make(chan result, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != cbPath {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("state") != state {
			http.Error(w, "invalid state", http.StatusBadRequest)
			return
		}
		c, e := r.URL.Query().Get("code"), r.URL.Query().Get("error")
		fmt.Fprintln(w, "login received, you can close this page.")
		ch <- result{c, e}
	})}
	defer srv.Close()
	go srv.Serve(ln)

	select {
	case r := <-ch:
		if r.err != "" {
			return errors.New("授权失败: " + r.err)
		}
		return exchangeCode(r.code, redir, verifier)
	case <-time.After(5 * time.Minute):
		return errors.New("等待授权超时")
	}
}

func exchangeCode(code, redir, verifier string) error {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {conf.ClientID},
		"client_secret": {conf.ClientSecret},
		"redirect_uri":  {redir},
		"code_verifier": {verifier},
	}
	resp, err := http.PostForm(tokenEndpoint, form)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("换票失败 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tr struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(body, &tr); err != nil {
		return err
	}
	conf.AccessToken, conf.Expiry, conf.RefreshToken = tr.AccessToken, time.Now().Unix()+tr.ExpiresIn, tr.RefreshToken
	if err := saveConfig(); err != nil {
		return err
	}
	fmt.Printf("已保存凭据到 %s\n", path)
	return nil
}

func matchFlagOpt(args []string, i int, name string) (val string, next int, matched bool, err error) {
	a := args[i]
	single, dbl := "-"+name, "--"+name
	switch {
	case a == single || a == dbl:
		if i+1 >= len(args) {
			return "", i, true, fmt.Errorf("参数 %s 缺少值", a)
		}
		return args[i+1], i + 1, true, nil
	case strings.HasPrefix(a, single+"="):
		return strings.TrimPrefix(a, single+"="), i, true, nil
	case strings.HasPrefix(a, dbl+"="):
		return strings.TrimPrefix(a, dbl+"="), i, true, nil
	default:
		return "", i, false, nil
	}
}

func parseGlobalArgs(args []string, defCfg string) (cfg, sub string, rest []string) {
	cfg = defCfg
	i := 0
	for i < len(args) {
		val, next, ok, err := matchFlagOpt(args, i, "config")
		if !ok || err != nil {
			break
		}
		cfg = val
		i = next + 1
	}
	rest = append([]string(nil), args[i:]...)
	sub = "cli"
	if len(rest) > 0 {
		switch rest[0] {
		case "login", "cli", "hub", "token":
			sub, rest = rest[0], rest[1:]
		case "run":
			sub, rest = "cli", rest[1:]
		}
	}
	return cfg, sub, rest
}

func parseRunArgs(args []string) (agyBin string, port int, extra []string, err error) {
	agyBin = "agy"
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			extra = append(extra, args[i+1:]...)
			break
		}
		if val, next, ok, ferr := matchFlagOpt(args, i, "agy"); ok {
			if ferr != nil {
				return "", 0, nil, ferr
			}
			agyBin = val
			i = next
			continue
		}
		if val, next, ok, ferr := matchFlagOpt(args, i, "port"); ok {
			if ferr != nil {
				return "", 0, nil, ferr
			}
			p, perr := strconv.Atoi(val)
			if perr != nil {
				return "", 0, nil, fmt.Errorf("无效端口 %q: %w", val, perr)
			}
			port = p
			i = next
			continue
		}
		extra = append(extra, args[i])
	}
	return agyBin, port, extra, nil
}

func extractGeminiDir(args []string) (dir string, found bool) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if val, next, ok, err := matchFlagOpt(args, i, "gemini_dir"); ok {
			if err == nil {
				dir, found = val, true
				i = next
			}
		}
	}
	return dir, found
}

func syncCLITokenFiles(geminiDir, access, refresh string, expiry int64) error {
	cliDir := filepath.Join(geminiDir, "antigravity-cli")
	cacheDir := filepath.Join(cliDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}

	marker := filepath.Join(cacheDir, "antigravity-keyring-unavailable")
	if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(marker, nil, 0o600); err != nil {
			return err
		}
	}
	now := time.Now()
	if err := os.Chtimes(marker, now, now); err != nil {
		return err
	}

	var payload struct {
		Token struct {
			AccessToken  string `json:"access_token"`
			TokenType    string `json:"token_type"`
			RefreshToken string `json:"refresh_token"`
			Expiry       string `json:"expiry"`
		} `json:"token"`
		AuthMethod string `json:"auth_method"`
	}
	payload.Token.AccessToken = access
	payload.Token.TokenType = "Bearer"
	payload.Token.RefreshToken = refresh
	payload.Token.Expiry = time.Unix(expiry, 0).UTC().Format(time.RFC3339)
	payload.AuthMethod = "consumer"

	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(cliDir, "antigravity-oauth-token.*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, filepath.Join(cliDir, "antigravity-oauth-token"))
}

func waitProcess(cmd *exec.Cmd, ignoreSIGINT bool) error {
	sig := make(chan os.Signal, 1)
	if ignoreSIGINT {
		signal.Ignore(syscall.SIGINT)
		signal.Notify(sig, syscall.SIGTERM)
	} else {
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	}
	defer signal.Stop(sig)

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		return err
	case <-sig:
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-done:
			return err
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			return <-done
		}
	}
}

func snapshotCreds() (access, refresh string, expiry int64) {
	mu.Lock()
	defer mu.Unlock()
	return conf.AccessToken, conf.RefreshToken, conf.Expiry
}

func cmdCLI(args []string) error {
	agy, _, extra, err := parseRunArgs(args)
	if err != nil {
		return err
	}
	if err := ensureLoggedIn(); err != nil {
		return err
	}
	if _, err := ensureTokenWithMargin(10 * time.Minute); err != nil {
		return err
	}

	geminiDir, hasDir := extractGeminiDir(extra)
	var cmdArgs []string
	if !hasDir {
		geminiDir = filepath.Join(filepath.Dir(path), "gemini")
		cmdArgs = append(cmdArgs, "--gemini_dir="+geminiDir)
	}
	cmdArgs = append(cmdArgs, extra...)

	access, refresh, expiry := snapshotCreds()
	if err := syncCLITokenFiles(geminiDir, access, refresh, expiry); err != nil {
		return err
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		lastSync := time.Now()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				mu.Lock()
				needRefresh := tokenExpiredWithin(5 * time.Minute)
				mu.Unlock()
				if needRefresh {
					if _, err := ensureTokenWithMargin(5 * time.Minute); err != nil {
						continue
					}
					a, r, e := snapshotCreds()
					if err := syncCLITokenFiles(geminiDir, a, r, e); err == nil {
						lastSync = time.Now()
					}
					continue
				}
				if time.Since(lastSync) >= 15*time.Minute {
					a, r, e := snapshotCreds()
					if err := syncCLITokenFiles(geminiDir, a, r, e); err == nil {
						lastSync = time.Now()
					}
				}
			}
		}
	}()

	cmd := exec.Command(agy, cmdArgs...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		return err
	}
	return waitProcess(cmd, true)
}

func cmdHub(args []string) error {
	agy, port, extra, err := parseRunArgs(args)
	if err != nil {
		return err
	}
	if err := ensureLoggedIn(); err != nil {
		return err
	}

	if _, err := ensureToken(); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer ln.Close()

	bridgeToken := randB64(32)
	go http.Serve(ln, &bridge{token: bridgeToken})

	cmdArgs := []string{
		"--hub",
		"--host_bridge_url=http://" + ln.Addr().String(),
		"--read_host_bridge_token_from_stdin",
		"--use_host_auth=true",
	}
	cmdArgs = append(cmdArgs, extra...)

	cmd := exec.Command(agy, cmdArgs...)
	cmd.Env = append(os.Environ(), "AGY_ENABLE_HUB=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	io.WriteString(stdin, bridgeToken+"\n")
	stdin.Close()

	return waitProcess(cmd, false)
}

func randB64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func main() {
	home, _ := os.UserHomeDir()
	defPath := filepath.Join(home, ".config", "agy-gemini", "config.json")
	cfgPath, sub, rest := parseGlobalArgs(os.Args[1:], defPath)

	if err := loadConfig(cfgPath); err != nil {
		conf = Config{ClientID: defClientID, ClientSecret: defaultClientSecret(), Scopes: defaultScopes}
		path = cfgPath
	}
	if v := os.Getenv("AGY_GEMINI_CLIENT_ID"); v != "" {
		conf.ClientID = v
	}
	if v := os.Getenv("AGY_GEMINI_CLIENT_SECRET"); v != "" {
		conf.ClientSecret = v
	}

	var err error
	switch sub {
	case "login":
		err = cmdLogin(rest)
	case "token":
		var t string
		t, err = ensureToken()
		if err == nil {
			fmt.Println(t)
		}
	case "hub":
		err = cmdHub(rest)
	default:
		err = cmdCLI(rest)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
