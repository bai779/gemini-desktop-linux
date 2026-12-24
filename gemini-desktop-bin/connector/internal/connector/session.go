package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gemini-connector/internal/proto"
	"gemini-connector/internal/rpc"
	"gemini-connector/internal/tools"
)

const (
	sessionRetryBase            = 2 * time.Second
	sessionRetryMax             = 30 * time.Second
	immediateReconnectMinUptime = 5 * time.Second

	defaultSessionRemoveGrace  = 250 * time.Millisecond
	defaultDetachedIdleTimeout = 10 * time.Minute
	noActiveSessionRetryDelay  = 350 * time.Millisecond
	maxNoActiveSessionRetries  = 2
	maxToolBatchConcurrency    = 8

	maxToolLogFieldBytes = 160
	maxToolLogTotalBytes = 512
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

	// Guarded by SessionManager.mu.
	skipEnd        bool
	ended          bool
	chatIDs        map[string]bool
	connected      bool
	inFlightTools  int
	detached       bool
	detachedAt     time.Time
	removeAfter    time.Time
	handoffPending bool
}

// SessionManager supervises per-conversation ExecuteRemoteTools streams.
type SessionManager struct {
	opener              StreamOpener
	deviceID            func() string
	authState           func() (acctKey string, acctSeq uint64, valid bool)
	onAuthError         func()
	onNeedToken         func()
	onSessionEnd        func(chatID string)
	dispatcher          *tools.Dispatcher
	folders             *tools.FolderStore
	toolLogDetail       string
	removeGrace         time.Duration
	detachedIdleTimeout time.Duration
	retryBase           time.Duration
	noActiveRetries     int
	noActiveRetryDelay  time.Duration
	now                 func() time.Time
	log                 *log.Logger

	mu            sync.Mutex
	rootCtx       context.Context
	desired       []string
	active        map[string]*managedSession
	failed        map[string]uint64
	keyGen        map[string]uint64
	generation    uint64
	graceTimer    *time.Timer
	graceDeadline time.Time
	wg            sync.WaitGroup
}

// SessionManagerConfig configures a SessionManager.
type SessionManagerConfig struct {
	Opener             StreamOpener
	DeviceID           func() string
	AuthState          func() (string, uint64, bool)
	OnAuthError        func()
	OnNeedToken        func()
	OnSessionEnd       func(chatID string)
	Dispatcher         *tools.Dispatcher
	Folders            *tools.FolderStore
	ToolLogDetail      string
	RemoveGrace         time.Duration
	DetachedIdleTimeout time.Duration
	NoActiveRetries     int
	NoActiveRetryDelay  time.Duration
	Now                 func() time.Time
	Logger              *log.Logger
}

// NewSessionManager constructs a SessionManager.
func NewSessionManager(cfg SessionManagerConfig) *SessionManager {
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	removeGrace := cfg.RemoveGrace
	if removeGrace == 0 {
		removeGrace = defaultSessionRemoveGrace
	} else if removeGrace < 0 {
		removeGrace = 0
	}
	detachedIdleTimeout := cfg.DetachedIdleTimeout
	if detachedIdleTimeout == 0 {
		detachedIdleTimeout = defaultDetachedIdleTimeout
	} else if detachedIdleTimeout < 0 {
		detachedIdleTimeout = 0
	}
	noActiveRetries := cfg.NoActiveRetries
	if noActiveRetries == 0 {
		noActiveRetries = maxNoActiveSessionRetries
	} else if noActiveRetries < 0 {
		noActiveRetries = 0
	}
	noActiveRetryDelay := cfg.NoActiveRetryDelay
	if noActiveRetryDelay <= 0 {
		noActiveRetryDelay = noActiveSessionRetryDelay
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SessionManager{
		opener:              cfg.Opener,
		deviceID:            cfg.DeviceID,
		authState:           cfg.AuthState,
		onAuthError:         cfg.OnAuthError,
		onNeedToken:         cfg.OnNeedToken,
		onSessionEnd:        cfg.OnSessionEnd,
		dispatcher:          cfg.Dispatcher,
		folders:             cfg.Folders,
		toolLogDetail:       normalizeToolLogDetail(cfg.ToolLogDetail),
		removeGrace:         removeGrace,
		detachedIdleTimeout: detachedIdleTimeout,
		retryBase:           sessionRetryBase,
		noActiveRetries:     noActiveRetries,
		noActiveRetryDelay:  noActiveRetryDelay,
		now:                 nowFn,
		log:                 logger,
		active:              make(map[string]*managedSession),
		failed:              make(map[string]uint64),
		keyGen:              make(map[string]uint64),
	}
}

func normalizeToolLogDetail(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "names":
		return "names"
	case "full":
		return "full"
	default:
		return "off"
	}
}

// SetDesired updates the desired list of conversation routing keys and reconciles streams.
func (sm *SessionManager) SetDesired(ctx context.Context, keys []string) {
	sm.mu.Lock()
	if ctx != nil && ctx.Err() == nil {
		sm.rootCtx = ctx
	}
	seen := make(map[string]bool, len(keys))
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, k)
	}
	prevSet := make(map[string]bool, len(sm.desired))
	for _, k := range sm.desired {
		prevSet[k] = true
	}
	sameSet := len(clean) > 0 && len(clean) == len(sm.desired)
	if sameSet {
		for _, k := range clean {
			if !prevSet[k] {
				sameSet = false
				break
			}
		}
	}
	sm.desired = clean
	sm.generation++
	if sameSet {
		for _, k := range clean {
			sm.keyGen[k] = sm.generation
			delete(sm.failed, k)
			if sess, ok := sm.active[k]; ok {
				sess.handoffPending = true
			}
		}
	} else {
		for _, k := range clean {
			if !prevSet[k] {
				sm.keyGen[k] = sm.generation
				delete(sm.failed, k)
			}
		}
		for k := range prevSet {
			if !seen[k] {
				delete(sm.failed, k)
				delete(sm.keyGen, k)
			}
		}
	}
	rctx := sm.rootCtx
	sm.mu.Unlock()

	if rctx != nil && rctx.Err() == nil {
		sm.Reconcile(rctx)
	}
}

// ReconnectAll cancels all active ExecuteRemoteTools streams without ending their
// desired chat commands and immediately triggers reconciliation under the root context.
// Detached sessions that are no longer desired are ended cleanly.
func (sm *SessionManager) ReconnectAll(reason string) {
	sm.mu.Lock()
	count := len(sm.active)
	if count > 0 {
		sm.log.Printf("[connector] Reconnecting %d active session(s) (%s).", count, reason)
	}
	var endedChatIDs []string
	for key, sess := range sm.active {
		if sm.isDesiredLocked(key) {
			sess.skipEnd = true
		} else {
			endedChatIDs = append(endedChatIDs, sm.markEndedLocked(sess)...)
		}
		sess.removeAfter = time.Time{}
		sess.detached = false
		sess.detachedAt = time.Time{}
		sess.cancel()
		delete(sm.active, key)
	}
	sm.scheduleGraceLocked(time.Time{}, time.Time{})
	// Clear terminal failure latches so active desired sessions can recover after env_change.
	clear(sm.failed)
	if len(endedChatIDs) > 0 {
		sm.wg.Add(1)
	}
	ctx := sm.rootCtx
	sm.mu.Unlock()

	if len(endedChatIDs) > 0 {
		sm.notifySessionEnds(endedChatIDs)
		sm.wg.Done()
	}
	if ctx != nil && ctx.Err() == nil {
		sm.Reconcile(ctx)
	}
}

// RetryFailed clears terminal failure latches so failed desired sessions can
// recover without tearing down currently healthy active streams.
func (sm *SessionManager) RetryFailed(reason string) {
	sm.mu.Lock()
	count := len(sm.failed)
	if count == 0 {
		sm.mu.Unlock()
		return
	}
	sm.log.Printf("[connector] Retrying %d failed session(s) (%s).", count, reason)
	clear(sm.failed)
	ctx := sm.rootCtx
	sm.mu.Unlock()

	if ctx != nil && ctx.Err() == nil {
		sm.Reconcile(ctx)
	}
}

// Reconcile starts missing sessions and cancels removed or account-stale sessions.
func (sm *SessionManager) Reconcile(ctx context.Context) {
	if ctx == nil || ctx.Err() != nil {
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

	now := sm.now()
	var earliestGrace time.Time

	sm.mu.Lock()
	sm.rootCtx = ctx
	desiredSet := make(map[string]bool, len(sm.desired))
	for _, k := range sm.desired {
		desiredSet[k] = true
	}

	var endedChatIDs []string
	for key, sess := range sm.active {
		hardDrop := devID == "" || acctKey == "" || sess.acctKey != acctKey || sess.acctSeq != acctSeq
		if hardDrop {
			sess.removeAfter = time.Time{}
			sess.detached = false
			sess.detachedAt = time.Time{}
			sess.cancel()
			delete(sm.active, key)
			endedChatIDs = append(endedChatIDs, sm.markEndedLocked(sess)...)
			continue
		}
		if desiredSet[key] {
			if !sess.removeAfter.IsZero() {
				reopenFresh := sess.detached && sess.inFlightTools == 0 && !sess.detachedAt.IsZero() && !now.Before(sess.detachedAt.Add(sm.removeGrace))
				if reopenFresh {
					sm.log.Printf("[connector] Session %s re-desired after detached keepalive; opening fresh stream.", key)
					sess.skipEnd = true
					sess.removeAfter = time.Time{}
					sess.detached = false
					sess.detachedAt = time.Time{}
					sess.cancel()
					delete(sm.active, key)
					continue
				}
				sm.log.Printf("[connector] Session %s preserved across adjacent turn.", key)
				sess.removeAfter = time.Time{}
				sess.detached = false
				sess.detachedAt = time.Time{}
				sess.handoffPending = true
			}
			continue
		}
		grace, useDetached := sm.effectiveRemoveGraceLocked(sess)
		if sess.inFlightTools > 0 {
			if sess.detachedAt.IsZero() {
				sess.detachedAt = now
			}
			if sess.removeAfter.IsZero() {
				sess.detached = useDetached
				if useDetached {
					sm.log.Printf("[connector] Session %s left desired set while tool call is in flight; keeping stream alive (idle timeout %s).", key, grace)
				} else {
					sm.log.Printf("[connector] Session %s deferred removal for %s (tool call in flight).", key, grace)
				}
			}
			if grace > 0 {
				sess.removeAfter = now.Add(grace)
			} else {
				sess.removeAfter = now.Add(time.Millisecond)
			}
			if earliestGrace.IsZero() || sess.removeAfter.Before(earliestGrace) {
				earliestGrace = sess.removeAfter
			}
			continue
		}
		if grace <= 0 {
			sess.removeAfter = time.Time{}
			sess.detached = false
			sess.detachedAt = time.Time{}
			sess.cancel()
			delete(sm.active, key)
			endedChatIDs = append(endedChatIDs, sm.markEndedLocked(sess)...)
			continue
		}
		if sess.removeAfter.IsZero() {
			sess.detachedAt = now
			sess.detached = useDetached
			sess.removeAfter = now.Add(grace)
			if useDetached {
				sm.log.Printf("[connector] Session %s left desired set before SessionComplete; keeping stream alive (idle timeout %s).", key, grace)
			} else {
				sm.log.Printf("[connector] Session %s deferred removal for %s.", key, grace)
			}
		}
		if !now.Before(sess.removeAfter) {
			if sess.detached {
				sm.log.Printf("[connector] Session %s detached idle timeout reached; closing stream.", key)
			}
			sess.removeAfter = time.Time{}
			sess.detached = false
			sess.detachedAt = time.Time{}
			sess.cancel()
			delete(sm.active, key)
			endedChatIDs = append(endedChatIDs, sm.markEndedLocked(sess)...)
			continue
		}
		if earliestGrace.IsZero() || sess.removeAfter.Before(earliestGrace) {
			earliestGrace = sess.removeAfter
		}
	}
	sm.scheduleGraceLocked(now, earliestGrace)

	needToken := len(sm.desired) > 0 && devID != "" && !tokenValid
	if devID != "" && tokenValid {
		for _, key := range sm.desired {
			if _, exists := sm.active[key]; exists {
				continue
			}
			curGen := sm.keyGen[key]
			if failedGen, hasFailed := sm.failed[key]; hasFailed && failedGen == curGen {
				continue
			}
			sessCtx, cancel := context.WithCancel(ctx)
			sess := &managedSession{
				key:      key,
				acctKey:  acctKey,
				acctSeq:  acctSeq,
				startGen: curGen,
				cancel:   cancel,
				done:     make(chan struct{}),
			}
			sm.active[key] = sess
			sm.wg.Add(1)
			go sm.runLoop(sessCtx, sess, devID)
		}
	}
	if len(endedChatIDs) > 0 {
		sm.wg.Add(1)
	}
	sm.mu.Unlock()

	if needToken && sm.onNeedToken != nil {
		sm.onNeedToken()
	}
	if len(endedChatIDs) > 0 {
		defer sm.wg.Done()
		sm.notifySessionEnds(endedChatIDs)
	}
}

func (sm *SessionManager) effectiveRemoveGraceLocked(sess *managedSession) (time.Duration, bool) {
	if sess.connected && sm.detachedIdleTimeout > sm.removeGrace {
		return sm.detachedIdleTimeout, true
	}
	return sm.removeGrace, false
}

func (sm *SessionManager) rescheduleGraceLocked(now time.Time) {
	var earliest time.Time
	for _, sess := range sm.active {
		if sess.removeAfter.IsZero() {
			continue
		}
		if earliest.IsZero() || sess.removeAfter.Before(earliest) {
			earliest = sess.removeAfter
		}
	}
	sm.scheduleGraceLocked(now, earliest)
}

func (sm *SessionManager) scheduleGraceLocked(now, deadline time.Time) {
	if deadline.IsZero() {
		if sm.graceTimer != nil {
			sm.graceTimer.Stop()
			sm.graceTimer = nil
		}
		sm.graceDeadline = time.Time{}
		return
	}
	if sm.graceTimer != nil && deadline.Equal(sm.graceDeadline) {
		return
	}
	if sm.graceTimer != nil {
		sm.graceTimer.Stop()
	}
	wait := deadline.Sub(now)
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	sm.graceDeadline = deadline
	var timer *time.Timer
	timer = time.AfterFunc(wait, func() {
		sm.mu.Lock()
		if sm.graceTimer == timer {
			sm.graceTimer = nil
			sm.graceDeadline = time.Time{}
		}
		rctx := sm.rootCtx
		sm.mu.Unlock()
		if rctx != nil && rctx.Err() == nil {
			sm.Reconcile(rctx)
		}
	})
	sm.graceTimer = timer
}

func (sm *SessionManager) isDesiredLocked(key string) bool {
	return slices.Contains(sm.desired, key)
}

func (sm *SessionManager) markEndedLocked(sess *managedSession) []string {
	if sess.skipEnd || sess.ended {
		return nil
	}
	sess.ended = true
	ids := []string{sess.key}
	for id := range sess.chatIDs {
		if id != "" && id != sess.key {
			ids = append(ids, id)
		}
	}
	return ids
}

func (sm *SessionManager) notifySessionEnds(chatIDs []string) {
	for _, chatID := range chatIDs {
		if sm.onSessionEnd != nil {
			sm.onSessionEnd(chatID)
		} else if sm.dispatcher != nil && sm.dispatcher.Commands != nil {
			sm.dispatcher.Commands.TerminateChat(chatID)
		}
	}
}

func (sm *SessionManager) recordChatID(sess *managedSession, chatID string) {
	if chatID == "" || chatID == sess.key {
		return
	}
	sm.mu.Lock()
	if sess.chatIDs == nil {
		sess.chatIDs = make(map[string]bool)
	}
	sess.chatIDs[chatID] = true
	sm.mu.Unlock()
}

// AbortAccountAndWait cancels all active sessions belonging to accountKey and
// waits for their goroutines to finish (bounded by a 5s safety timeout).
func (sm *SessionManager) AbortAccountAndWait(accountKey string) {
	if accountKey == "" {
		return
	}
	sm.mu.Lock()
	var targets []*managedSession
	var endedChatIDs []string
	for key, sess := range sm.active {
		if sess.acctKey != accountKey {
			continue
		}
		sess.removeAfter = time.Time{}
		sess.cancel()
		delete(sm.active, key)
		endedChatIDs = append(endedChatIDs, sm.markEndedLocked(sess)...)
		targets = append(targets, sess)
	}
	if len(endedChatIDs) > 0 {
		sm.wg.Add(1)
	}
	sm.mu.Unlock()

	if len(endedChatIDs) > 0 {
		sm.notifySessionEnds(endedChatIDs)
		sm.wg.Done()
	}

	if len(targets) == 0 {
		return
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for _, sess := range targets {
		select {
		case <-sess.done:
		case <-timer.C:
			sm.log.Printf("[connector] Timed out waiting for aborted session %s during account clear.", sess.key)
			return
		}
	}
}

// Wait blocks until all active session loops exit.
func (sm *SessionManager) Wait() {
	sm.wg.Wait()
	sm.mu.Lock()
	sm.scheduleGraceLocked(time.Time{}, time.Time{})
	sm.mu.Unlock()
}

func (sm *SessionManager) runLoop(ctx context.Context, sess *managedSession, devID string) {
	defer sm.wg.Done()
	defer close(sess.done)
	handoff := false
	defer func() {
		sm.mu.Lock()
		if cur, ok := sm.active[sess.key]; ok && cur == sess {
			delete(sm.active, sess.key)
		}
		sm.rescheduleGraceLocked(sm.now())
		endedChatIDs := sm.markEndedLocked(sess)
		rctx := sm.rootCtx
		reconcileNow := handoff && sm.isDesiredLocked(sess.key)
		sm.mu.Unlock()
		sm.notifySessionEnds(endedChatIDs)
		if reconcileNow && rctx != nil && rctx.Err() == nil {
			go sm.Reconcile(rctx)
		}
	}()

	retryBase := sm.retryBase
	if retryBase <= 0 {
		retryBase = sessionRetryBase
	}
	backoff := retryBase
	noActiveAttempts := 0
	for {
		if ctx.Err() != nil {
			return
		}
		streamStart := sm.now()
		completed, connected, noActive, err := sm.runSingleStream(ctx, sess, devID)
		if completed {
			sm.mu.Lock()
			if sess.handoffPending && sm.isDesiredLocked(sess.key) {
				sess.skipEnd = true
				handoff = true
				sm.log.Printf("[connector] Session %s completed while follow-up turn is desired; handing off to new stream.", sess.key)
			} else if sm.isDesiredLocked(sess.key) {
				sm.failed[sess.key] = sess.startGen
			}
			sm.mu.Unlock()
			return
		}
		if noActive {
			sm.mu.Lock()
			stillDesired := sm.isDesiredLocked(sess.key)
			sm.mu.Unlock()
			if !stillDesired {
				sm.log.Printf("[connector] Session %s server reports no active session while detached; closing.", sess.key)
				return
			}
			noActiveAttempts++
			if noActiveAttempts <= sm.noActiveRetries {
				sm.log.Printf("[connector] Session %s server reports no active session (attempt %d/%d); retrying in %s.", sess.key, noActiveAttempts, sm.noActiveRetries, sm.noActiveRetryDelay)
				select {
				case <-ctx.Done():
					return
				case <-time.After(sm.noActiveRetryDelay):
				}
				continue
			}
			sm.log.Printf("[connector] Session %s server reports no active session; closing.", sess.key)
			sm.mu.Lock()
			sm.failed[sess.key] = sess.startGen
			sm.mu.Unlock()
			return
		}
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = retryBase
			noActiveAttempts = 0
		}
		if err != nil {
			sm.log.Printf("[connector] Session %s stream error: %v", sess.key, err)
			if rpc.IsAuthError(err) && sm.onAuthError != nil {
				sm.onAuthError()
			}
		}
		if connected && sm.now().Sub(streamStart) >= immediateReconnectMinUptime && isImmediateReconnectErr(err) {
			continue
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

func isImmediateReconnectErr(err error) bool {
	if err == nil || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	var se *rpc.StatusError
	return errors.As(err, &se) && (se.Code == rpc.CodeUnavailable || se.Code == rpc.CodeInternal)
}

func (sm *SessionManager) runSingleStream(ctx context.Context, sess *managedSession, devID string) (terminal bool, connected bool, noActive bool, err error) {
	stream, err := sm.opener(ctx)
	if err != nil {
		return false, false, false, fmt.Errorf("open ExecuteRemoteTools stream: %w", err)
	}
	defer stream.Close()

	if err := stream.Send(&proto.ExecuteRemoteToolsRequest{
		Connect: &proto.RemoteToolConnectRequest{
			SessionRoutingKey: sess.key,
			DeviceID:          devID,
		},
	}); err != nil {
		return false, false, false, fmt.Errorf("send connect: %w", err)
	}
	sm.log.Printf("[connector] Session %s connected. Waiting for tool calls...", sess.key)

	for {
		resp, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				sm.log.Printf("[connector] Session %s server closed the stream.", sess.key)
				return false, connected, false, nil
			}
			return false, connected, false, fmt.Errorf("recv: %w", err)
		}

		if resp.ConnectAck != nil {
			sm.log.Printf("[connector] Session %s ConnectAck: connected=%v", sess.key, resp.ConnectAck.Connected)
			if !resp.ConnectAck.Connected {
				return false, connected, true, nil
			}
			connected = true
			sm.mu.Lock()
			sess.connected = true
			if !sess.removeAfter.IsZero() && !sess.detached && sm.detachedIdleTimeout > sm.removeGrace {
				now := sm.now()
				sess.detached = true
				sess.removeAfter = now.Add(sm.detachedIdleTimeout)
				sm.rescheduleGraceLocked(now)
				sm.log.Printf("[connector] Session %s connected while pending removal; keeping stream alive (idle timeout %s).", sess.key, sm.detachedIdleTimeout)
			}
			sm.mu.Unlock()
		}

		if resp.ToolCall != nil && len(resp.ToolCall.FunctionCalls) > 0 {
			sm.log.Printf("[connector] ToolCall received: %d call(s)", len(resp.ToolCall.FunctionCalls))
			chatID := resp.ConversationID
			if chatID == "" {
				chatID = sess.key
			} else {
				sm.recordChatID(sess, chatID)
			}

			execCtx := tools.ExecContext{
				ChatID:     chatID,
				AccountKey: sess.acctKey,
			}
			responses, sendErr := func() ([]*proto.FunctionResponse, error) {
				sm.mu.Lock()
				sess.inFlightTools++
				if !sess.removeAfter.IsZero() {
					now := sm.now()
					grace, useDetached := sm.effectiveRemoveGraceLocked(sess)
					sess.detached = useDetached
					if grace > 0 {
						sess.removeAfter = now.Add(grace)
						sm.rescheduleGraceLocked(now)
					}
				}
				sm.mu.Unlock()

				defer func() {
					sm.mu.Lock()
					sess.inFlightTools--
					if !sm.isDesiredLocked(sess.key) && (!sess.removeAfter.IsZero() || !sess.detachedAt.IsZero()) {
						now := sm.now()
						grace, useDetached := sm.effectiveRemoveGraceLocked(sess)
						sess.detached = useDetached
						if grace > 0 {
							sess.removeAfter = now.Add(grace)
						} else {
							sess.removeAfter = now
						}
						sm.rescheduleGraceLocked(now)
					}
					sm.mu.Unlock()
				}()

				res := sm.executeFunctionCalls(ctx, execCtx, resp.ToolCall.FunctionCalls)
				err := stream.Send(&proto.ExecuteRemoteToolsRequest{
					ToolResult: &proto.ClientFunctionCallResult{
						FunctionResponses: res,
					},
				})
				return res, err
			}()
			if sendErr != nil {
				return false, connected, false, fmt.Errorf("send tool result: %w", sendErr)
			}
			sm.log.Printf("[connector] ToolResult sent (%d response(s)).", len(responses))
		}

		if resp.SessionComplete != nil {
			sm.log.Printf("[connector] Session %s SessionComplete.", sess.key)
			return true, connected, false, nil
		}
	}
}

func (sm *SessionManager) executeFunctionCalls(ctx context.Context, execCtx tools.ExecContext, calls []*proto.FunctionCall) []*proto.FunctionResponse {
	valid := make([]*proto.FunctionCall, 0, len(calls))
	for _, fc := range calls {
		if fc != nil {
			valid = append(valid, fc)
		}
	}
	if len(valid) == 0 {
		return nil
	}

	runOne := func(fc *proto.FunctionCall) *proto.FunctionResponse {
		var args map[string]any
		if fc.Args != nil {
			args = fc.Args.AsMap()
		}
		tr := sm.dispatcher.Dispatch(ctx, execCtx, fc.Name, args)
		sm.logToolExecution(fc.Name, args, tr.Data, tr.Attachments)

		rs, convErr := proto.RobinStructFromMap(tr.Data)
		if convErr != nil {
			rs, _ = proto.RobinStructFromMap(map[string]any{"error": convErr.Error()})
		}
		return &proto.FunctionResponse{
			Name:        fc.Name,
			ID:          fc.ID,
			Response:    rs,
			Attachments: toolAttachmentsToProto(tr.Attachments),
		}
	}

	if len(valid) == 1 {
		return []*proto.FunctionResponse{runOne(valid[0])}
	}

	responses := make([]*proto.FunctionResponse, len(valid))
	for i := 0; i < len(valid); {
		if !tools.IsParallelSafeTool(valid[i].Name) {
			responses[i] = runOne(valid[i])
			i++
			continue
		}
		j := i + 1
		for j < len(valid) && tools.IsParallelSafeTool(valid[j].Name) {
			j++
		}
		runLen := j - i
		if runLen == 1 {
			responses[i] = runOne(valid[i])
		} else {
			workers := runLen
			if workers > maxToolBatchConcurrency {
				workers = maxToolBatchConcurrency
			}
			sem := make(chan struct{}, workers)
			var wg sync.WaitGroup
			for idx := i; idx < j; idx++ {
				wg.Add(1)
				go func(pos int, fc *proto.FunctionCall) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					responses[pos] = runOne(fc)
				}(idx, valid[idx])
			}
			wg.Wait()
		}
		i = j
	}
	return responses
}

func toolAttachmentsToProto(atts []tools.ToolAttachment) []*proto.UserQueryAttachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]*proto.UserQueryAttachment, 0, len(atts))
	for _, att := range atts {
		src := att.FileSource
		if src == proto.FileSourceUnspecified {
			src = proto.FileSourceToolGenerated
		}
		if att.BlobID != "" {
			ft := att.FileType
			if ft == proto.FileTypeUnknown {
				ft = tools.MimeToBlobFileType(att.MimeType)
			}
			out = append(out, &proto.UserQueryAttachment{
				Name: att.Name,
				Blob: &proto.AttachmentBlob{
					BlobID:     att.BlobID,
					FileType:   ft,
					MimeType:   att.MimeType,
					FileSource: src,
					CacheKey:   att.CacheKey,
				},
			})
		} else if len(att.RawBytes) > 0 {
			out = append(out, &proto.UserQueryAttachment{
				Name: att.Name,
				FileRawContents: &proto.FileRawContents{
					FileBytes:  att.RawBytes,
					MimeType:   att.MimeType,
					FileSource: src,
				},
			})
		}
	}
	return out
}

func formatAttachmentSummary(atts []tools.ToolAttachment) string {
	if len(atts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(atts))
	for _, att := range atts {
		if att.BlobID != "" {
			parts = append(parts, fmt.Sprintf("%s %s blob=%s", att.Name, att.MimeType, att.BlobID))
		} else {
			parts = append(parts, fmt.Sprintf("%s %s inline=%dB", att.Name, att.MimeType, len(att.RawBytes)))
		}
	}
	return fmt.Sprintf(" attachments=%d [%s]", len(atts), strings.Join(parts, ", "))
}

func (sm *SessionManager) logToolExecution(name string, args, result map[string]any, atts []tools.ToolAttachment) {
	attSummary := formatAttachmentSummary(atts)
	switch sm.toolLogDetail {
	case "names":
		sm.log.Printf("[connector]   -> %s%s", name, attSummary)
	case "full":
		sm.log.Printf("[connector]   -> %s args=%s result=%s%s", name, formatSanitizedToolMap(args), formatSanitizedToolMap(result), attSummary)
	}
}

func formatSanitizedToolMap(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	sanitized := sanitizeToolValue("", m)
	b, err := json.Marshal(sanitized)
	if err != nil {
		return "{}"
	}
	if len(b) > maxToolLogTotalBytes {
		return truncateUTF8(string(b), maxToolLogTotalBytes) + "...(truncated)"
	}
	return string(b)
}

func sanitizeToolValue(key string, v any) any {
	if isSensitiveToolKey(key) {
		return "[REDACTED]"
	}
	switch x := v.(type) {
	case nil, bool, int, int64, float64:
		return x
	case *proto.RobinImage:
		if x == nil {
			return nil
		}
		n := 0
		if x.Value != nil {
			n = len(x.Value.Content)
		}
		return fmt.Sprintf("[image %dx%d %d bytes]", x.WidthPx, x.HeightPx, n)
	case string:
		if looksLikeSecretValue(x) {
			return "[REDACTED]"
		}
		if len(x) > maxToolLogFieldBytes {
			return truncateUTF8(x, maxToolLogFieldBytes) + fmt.Sprintf("...(%d bytes)", len(x))
		}
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = sanitizeToolValue(k, val)
		}
		return out
	case []any:
		const maxSliceItems = 16
		limit := len(x)
		if limit > maxSliceItems {
			limit = maxSliceItems
		}
		out := make([]any, 0, limit+1)
		for i := range limit {
			out = append(out, sanitizeToolValue(key, x[i]))
		}
		if len(x) > maxSliceItems {
			out = append(out, fmt.Sprintf("...(%d more)", len(x)-maxSliceItems))
		}
		return out
	case []string:
		const maxSliceItems = 16
		limit := len(x)
		if limit > maxSliceItems {
			limit = maxSliceItems
		}
		out := make([]any, 0, limit+1)
		for i := range limit {
			out = append(out, sanitizeToolValue(key, x[i]))
		}
		if len(x) > maxSliceItems {
			out = append(out, fmt.Sprintf("...(%d more)", len(x)-maxSliceItems))
		}
		return out
	default:
		s := fmt.Sprint(x)
		if looksLikeSecretValue(s) {
			return "[REDACTED]"
		}
		if len(s) > maxToolLogFieldBytes {
			return truncateUTF8(s, maxToolLogFieldBytes) + fmt.Sprintf("...(%d bytes)", len(s))
		}
		return s
	}
}

func isSensitiveToolKey(key string) bool {
	if key == "" {
		return false
	}
	lower := strings.ToLower(key)
	for _, pat := range []string{
		"token",
		"secret",
		"password",
		"passwd",
		"authorization",
		"cookie",
		"credential",
		"api_key",
		"apikey",
		"private_key",
		"auth_key",
		"access_key",
		"bearer",
	} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func looksLikeSecretValue(s string) bool {
	trimmed := strings.TrimSpace(s)
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{
		"bearer ",
		"ya29.",
		"1//",
		"gocspx-",
		"sk-",
		"ghp_",
		"glpat-",
		"-----begin ",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
