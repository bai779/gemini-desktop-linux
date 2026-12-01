package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"gemini-connector/internal/proto"
	"gemini-connector/internal/rpc"
	"gemini-connector/internal/tools"
)

const (
	sessionRetryBase = 2 * time.Second
	sessionRetryMax  = 30 * time.Second
)

// StreamOpener opens an ExecuteRemoteTools bidirectional stream.
type StreamOpener func(ctx context.Context) (*rpc.Stream[*proto.ExecuteRemoteToolsRequest, proto.ExecuteRemoteToolsResponse, *proto.ExecuteRemoteToolsResponse], error)

type managedSession struct {
	key      string
	acctKey  string
	acctSeq  uint64
	startGen uint64
	cancel   context.CancelFunc
	done     chan struct{}
}

// SessionManager supervises per-conversation ExecuteRemoteTools streams.
type SessionManager struct {
	opener      StreamOpener
	deviceID    func() string
	authState   func() (acctKey string, acctSeq uint64, valid bool)
	onAuthError func()
	dispatcher  *tools.Dispatcher
	folders     *tools.FolderStore
	log         *log.Logger

	mu         sync.Mutex
	desired    []string
	active     map[string]*managedSession
	failed     map[string]uint64
	generation uint64
	wg         sync.WaitGroup
}

// SessionManagerConfig configures a SessionManager.
type SessionManagerConfig struct {
	Opener      StreamOpener
	DeviceID    func() string
	AuthState   func() (string, uint64, bool)
	OnAuthError func()
	Dispatcher  *tools.Dispatcher
	Folders     *tools.FolderStore
	Logger      *log.Logger
}

// NewSessionManager constructs a SessionManager.
func NewSessionManager(cfg SessionManagerConfig) *SessionManager {
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	return &SessionManager{
		opener:      cfg.Opener,
		deviceID:    cfg.DeviceID,
		authState:   cfg.AuthState,
		onAuthError: cfg.OnAuthError,
		dispatcher:  cfg.Dispatcher,
		folders:     cfg.Folders,
		log:         logger,
		active:      make(map[string]*managedSession),
		failed:      make(map[string]uint64),
	}
}

// SetDesired updates the desired list of conversation routing keys and reconciles streams.
func (sm *SessionManager) SetDesired(ctx context.Context, keys []string) {
	sm.mu.Lock()
	seen := make(map[string]bool, len(keys))
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, k)
	}
	sm.desired = clean
	sm.generation++
	sm.mu.Unlock()

	sm.Reconcile(ctx)
}

// Reconcile starts missing sessions and cancels removed or account-stale sessions.
func (sm *SessionManager) Reconcile(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	devID := ""
	if sm.deviceID != nil {
		devID = sm.deviceID()
	}
	acctKey, acctSeq, tokenValid := "", uint64(0), false
	if sm.authState != nil {
		acctKey, acctSeq, tokenValid = sm.authState()
	}

	sm.mu.Lock()
	desiredSet := make(map[string]bool, len(sm.desired))
	for _, k := range sm.desired {
		desiredSet[k] = true
	}

	for key, sess := range sm.active {
		if !desiredSet[key] || !tokenValid || devID == "" || sess.acctKey != acctKey || sess.acctSeq != acctSeq {
			sess.cancel()
			delete(sm.active, key)
			if sm.dispatcher != nil && sm.dispatcher.Commands != nil {
				sm.dispatcher.Commands.TerminateChat(key)
			}
		}
	}

	if devID != "" && tokenValid {
		for _, key := range sm.desired {
			if _, exists := sm.active[key]; exists {
				continue
			}
			if failedGen, hasFailed := sm.failed[key]; hasFailed && failedGen == sm.generation {
				continue
			}
			sessCtx, cancel := context.WithCancel(ctx)
			sess := &managedSession{
				key:      key,
				acctKey:  acctKey,
				acctSeq:  acctSeq,
				startGen: sm.generation,
				cancel:   cancel,
				done:     make(chan struct{}),
			}
			sm.active[key] = sess
			sm.wg.Add(1)
			go sm.runLoop(sessCtx, sess, devID)
		}
	}
	sm.mu.Unlock()
}

// Wait blocks until all active session loops exit.
func (sm *SessionManager) Wait() {
	sm.wg.Wait()
}

func (sm *SessionManager) runLoop(ctx context.Context, sess *managedSession, devID string) {
	defer sm.wg.Done()
	defer close(sess.done)
	defer func() {
		sm.mu.Lock()
		if cur, ok := sm.active[sess.key]; ok && cur == sess {
			delete(sm.active, sess.key)
		}
		sm.mu.Unlock()
	}()

	backoff := sessionRetryBase
	for {
		if ctx.Err() != nil {
			return
		}
		completed, err := sm.runSingleStream(ctx, sess, devID)
		if completed {
			sm.mu.Lock()
			sm.failed[sess.key] = sess.startGen
			sm.mu.Unlock()
			return
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			sm.log.Printf("[connector] Session %s stream error: %v", sess.key, err)
			if rpc.IsAuthError(err) && sm.onAuthError != nil {
				sm.onAuthError()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > sessionRetryMax {
			backoff = sessionRetryMax
		}
	}
}

func (sm *SessionManager) runSingleStream(ctx context.Context, sess *managedSession, devID string) (terminal bool, err error) {
	stream, err := sm.opener(ctx)
	if err != nil {
		return false, fmt.Errorf("open ExecuteRemoteTools stream: %w", err)
	}
	defer stream.Close()

	if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
		Connect: &proto.RemoteToolConnectRequest{
			SessionRoutingKey: sess.key,
			DeviceID:          devID,
		},
	}); err != nil {
		return false, fmt.Errorf("send connect: %w", err)
	}
	sm.log.Printf("[connector] Connected. Waiting for tool calls...")

	for {
		resp, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				sm.log.Printf("[connector] Server closed the stream.")
				return false, nil
			}
			return false, fmt.Errorf("recv: %w", err)
		}

		if resp.ConnectAck != nil {
			sm.log.Printf("[connector] ConnectAck: connected=%v", resp.ConnectAck.Connected)
			if !resp.ConnectAck.Connected {
				sm.log.Printf("[connector] Server reports no active session; closing.")
				return true, nil
			}
		}

		if resp.ToolCall != nil && len(resp.ToolCall.FunctionCalls) > 0 {
			sm.log.Printf("[connector] ToolCall received: %d call(s)", len(resp.ToolCall.FunctionCalls))
			chatID := resp.ConversationID
			if chatID == "" {
				chatID = sess.key
			}

			responses := make([]*proto.FunctionResponse, 0, len(resp.ToolCall.FunctionCalls))
			for _, fc := range resp.ToolCall.FunctionCalls {
				if fc == nil {
					continue
				}
				var args map[string]any
				if fc.Args != nil {
					args = fc.Args.AsMap()
				}
				execCtx := tools.ExecContext{
					ChatID:     chatID,
					AccountKey: sess.acctKey,
				}
				tr := sm.dispatcher.Dispatch(ctx, execCtx, fc.Name, args)
				sm.log.Printf("[connector]   -> %s", fc.Name)

				rs, convErr := proto.RobinStructFromMap(tr.Data)
				if convErr != nil {
					rs, _ = proto.RobinStructFromMap(map[string]any{"error": convErr.Error()})
				}
				responses = append(responses, &proto.FunctionResponse{
					Name:     fc.Name,
					ID:       fc.ID,
					Response: rs,
				})
			}

			if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
				ToolResult: &proto.ClientFunctionCallResult{
					FunctionResponses: responses,
				},
			}); err != nil {
				return false, fmt.Errorf("send tool result: %w", err)
			}
			sm.log.Printf("[connector] ToolResult sent (%d response(s)).", len(responses))
		}

		if resp.SessionComplete != nil {
			sm.log.Printf("[connector] SessionComplete.")
			return true, nil
		}
	}
}
