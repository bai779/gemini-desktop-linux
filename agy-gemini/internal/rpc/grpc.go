package rpc

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"agy-gemini/internal/proto"
)

const (
	// DefaultEndpoint is the primary production Gemini Robin gRPC host.
	DefaultEndpoint = "https://robinfrontend-pa.googleapis.com"
	// DefaultAPIKey is the macOS Gemini.app production GMS API key.
	DefaultAPIKey = "AIzaSyCdp-tyumnVxYPL7vPBPmkVJMokbE2NjA4"
	// DefaultBundleID is the macOS Gemini.app bundle identifier header value.
	DefaultBundleID = "com.google.GeminiMacOS"
	// DefaultUserAgent is the macOS Gemini.app gRPC user-agent string.
	DefaultUserAgent = "JanusMacOS grpc-swift grpc-objc"

	HeaderAuthorization = "Authorization"
	HeaderAPIKey        = "X-Goog-Api-Key"
	HeaderBundleID      = "X-Ios-Bundle-Identifier"
	HeaderUserAgent     = "User-Agent"
	HeaderServerToken   = "X-Server-Token"
	HeaderClientPCtx    = "X-Client-Pctx"
	HeaderFieldMask     = "X-Goog-Fieldmask"
	HeaderExt525004135  = "X-Goog-Ext-525004135-Bin"

	RobinServicePrefix        = "/assistant.mobile.robin.RobinService/"
	GeminiNotifyServicePrefix = "/assistant.mobile.robin.notify.GeminiNotifyService/"

	maxGRPCFrameSize = 64 * 1024 * 1024 // 64 MiB
)

// Standard gRPC status codes.
const (
	CodeOK                 = 0
	CodeCancelled          = 1
	CodeUnknown            = 2
	CodeInvalidArgument    = 3
	CodeDeadlineExceeded   = 4
	CodeNotFound           = 5
	CodeAlreadyExists      = 6
	CodePermissionDenied   = 7
	CodeResourceExhausted  = 8
	CodeFailedPrecondition = 9
	CodeAborted            = 10
	CodeOutOfRange         = 11
	CodeUnimplemented      = 12
	CodeInternal           = 13
	CodeUnavailable        = 14
	CodeDataLoss           = 15
	CodeUnauthenticated    = 16
)

// StatusError represents a non-OK gRPC status returned by the server.
type StatusError struct {
	Code       int
	Message    string
	HTTPStatus int
}

func (e *StatusError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("grpc status %d: %s", e.Code, e.Message)
	}
	if e.HTTPStatus != 0 {
		return fmt.Sprintf("grpc status %d (http %d)", e.Code, e.HTTPStatus)
	}
	return fmt.Sprintf("grpc status %d", e.Code)
}

// TokenProvider returns a fresh OAuth2 bearer access token.
type TokenProvider func(ctx context.Context) (string, error)

// ClientConfig configures a gRPC HTTP/2 Client.
type ClientConfig struct {
	Endpoint             string
	TokenProvider        TokenProvider
	APIKey               string
	BundleID             string
	UserAgent            string
	ServerToken          string
	ClientPCtx           string
	FieldMask            string
	Ext525004135         []byte
	ExtraHeaders         http.Header
	UseOnePlatformPrefix bool
	InsecureH2C          bool
	TLSConfig            *tls.Config
	HTTPClient           *http.Client
}

// Client is a stdlib-only HTTP/2 gRPC client for RobinService and GeminiNotifyService.
type Client struct {
	cfg        ClientConfig
	endpoint   string
	httpClient *http.Client
}

// NewClient creates a new HTTP/2 gRPC client.
func NewClient(cfg ClientConfig) *Client {
	ep := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if ep == "" {
		ep = DefaultEndpoint
	}
	if cfg.APIKey == "" {
		cfg.APIKey = DefaultAPIKey
	}
	if cfg.BundleID == "" {
		cfg.BundleID = DefaultBundleID
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = DefaultUserAgent
	}

	h2c := cfg.InsecureH2C || strings.HasPrefix(ep, "http://")
	hc := cfg.HTTPClient
	if hc == nil {
		protocols := new(http.Protocols)
		if h2c {
			protocols.SetUnencryptedHTTP2(true)
		} else {
			protocols.SetHTTP2(true)
		}
		tr := &http.Transport{
			Protocols:         protocols,
			ForceAttemptHTTP2: !h2c,
			TLSClientConfig:   cfg.TLSConfig,
		}
		hc = &http.Client{Transport: tr}
	}

	return &Client{
		cfg:        cfg,
		endpoint:   ep,
		httpClient: hc,
	}
}

// Endpoint returns the configured base endpoint URL.
func (c *Client) Endpoint() string {
	return c.endpoint
}

// CloseIdleConnections releases idle HTTP/2 connections held by the underlying transport.
func (c *Client) CloseIdleConnections() {
	if tr, ok := c.httpClient.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

func (c *Client) buildURL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if c.cfg.UseOnePlatformPrefix && !strings.HasPrefix(path, "/$rpc/") {
		path = "/$rpc" + path
	}
	return c.endpoint + path
}

func (c *Client) applyHeaders(ctx context.Context, h http.Header) error {
	h.Set("Content-Type", "application/grpc")
	h.Set("Te", "trailers")
	h.Set("Grpc-Accept-Encoding", "identity,gzip")
	h.Set(HeaderAPIKey, c.cfg.APIKey)
	h.Set(HeaderBundleID, c.cfg.BundleID)
	h.Set(HeaderUserAgent, c.cfg.UserAgent)

	if c.cfg.TokenProvider != nil {
		tok, err := c.cfg.TokenProvider(ctx)
		if err != nil {
			return fmt.Errorf("rpc: token provider: %w", err)
		}
		if tok != "" {
			if strings.HasPrefix(tok, "Bearer ") {
				h.Set(HeaderAuthorization, tok)
			} else {
				h.Set(HeaderAuthorization, "Bearer "+tok)
			}
		}
	}
	if c.cfg.ServerToken != "" {
		h.Set(HeaderServerToken, c.cfg.ServerToken)
	}
	if c.cfg.ClientPCtx != "" {
		h.Set(HeaderClientPCtx, c.cfg.ClientPCtx)
	}
	if c.cfg.FieldMask != "" {
		h.Set(HeaderFieldMask, c.cfg.FieldMask)
	}
	if len(c.cfg.Ext525004135) > 0 {
		h.Set(HeaderExt525004135, base64.RawStdEncoding.EncodeToString(c.cfg.Ext525004135))
	}
	for k, vals := range c.cfg.ExtraHeaders {
		for _, v := range vals {
			h.Add(k, v)
		}
	}
	return nil
}

// --- gRPC 5-byte Length-Prefixed Framing ---

// EncodeFrame wraps payload in a 5-byte uncompressed gRPC frame header.
func EncodeFrame(payload []byte) []byte {
	out := make([]byte, 5+len(payload))
	out[0] = 0 // uncompressed
	binary.BigEndian.PutUint32(out[1:5], uint32(len(payload)))
	copy(out[5:], payload)
	return out
}

// WriteFrame writes a single uncompressed gRPC length-prefixed frame to w.
func WriteFrame(w io.Writer, payload []byte) error {
	if len(payload) > maxGRPCFrameSize {
		return fmt.Errorf("rpc: frame size %d exceeds maximum %d", len(payload), maxGRPCFrameSize)
	}
	var hdr [5]byte
	hdr[0] = 0
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadFrame reads a single gRPC length-prefixed frame from r.
// Returns io.EOF when the stream ends cleanly at a frame boundary.
func ReadFrame(r io.Reader) ([]byte, error) {
	var hdr [5]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return nil, io.EOF
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("rpc: truncated gRPC frame header: %w", err)
		}
		return nil, err
	}
	compressed := hdr[0]
	length := binary.BigEndian.Uint32(hdr[1:5])
	if length > maxGRPCFrameSize {
		return nil, fmt.Errorf("rpc: incoming frame size %d exceeds maximum %d", length, maxGRPCFrameSize)
	}
	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, fmt.Errorf("rpc: truncated gRPC frame body: %w", err)
		}
	}
	switch compressed {
	case 0:
		return payload, nil
	case 1:
		gz, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("rpc: gzip frame header: %w", err)
		}
		defer gz.Close()
		out, err := io.ReadAll(io.LimitReader(gz, maxGRPCFrameSize+1))
		if err != nil {
			return nil, fmt.Errorf("rpc: gzip frame decode: %w", err)
		}
		if len(out) > maxGRPCFrameSize {
			return nil, fmt.Errorf("rpc: decompressed frame exceeds maximum %d", maxGRPCFrameSize)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("rpc: unsupported gRPC compression flag %d", compressed)
	}
}

// WriteMessage marshals msg and writes it as a gRPC frame to w.
func WriteMessage(w io.Writer, msg proto.Message) error {
	payload, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("rpc: marshal message: %w", err)
	}
	return WriteFrame(w, payload)
}

// ReadMessage reads a gRPC frame from r and unmarshals it into msg.
func ReadMessage(r io.Reader, msg proto.Message) error {
	payload, err := ReadFrame(r)
	if err != nil {
		return err
	}
	if msg == nil {
		return nil
	}
	if err := proto.Unmarshal(payload, msg); err != nil {
		return fmt.Errorf("rpc: unmarshal message: %w", err)
	}
	return nil
}

func checkGRPCStatus(resp *http.Response) error {
	statusStr := resp.Trailer.Get("Grpc-Status")
	msgStr := resp.Trailer.Get("Grpc-Message")
	if statusStr == "" {
		statusStr = resp.Header.Get("Grpc-Status")
		if msgStr == "" {
			msgStr = resp.Header.Get("Grpc-Message")
		}
	}
	if msgStr != "" {
		if unescaped, err := url.PathUnescape(msgStr); err == nil {
			msgStr = unescaped
		}
	}
	if statusStr != "" {
		code, err := strconv.Atoi(strings.TrimSpace(statusStr))
		if err != nil {
			return &StatusError{Code: CodeUnknown, Message: fmt.Sprintf("invalid grpc-status %q: %s", statusStr, msgStr), HTTPStatus: resp.StatusCode}
		}
		if code != CodeOK {
			return &StatusError{Code: code, Message: msgStr, HTTPStatus: resp.StatusCode}
		}
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return &StatusError{
			Code:       httpStatusToGRPCCode(resp.StatusCode),
			Message:    http.StatusText(resp.StatusCode),
			HTTPStatus: resp.StatusCode,
		}
	}
	return nil
}

func httpStatusToGRPCCode(status int) int {
	switch status {
	case http.StatusBadRequest:
		return CodeInternal
	case http.StatusUnauthorized:
		return CodeUnauthenticated
	case http.StatusForbidden:
		return CodePermissionDenied
	case http.StatusNotFound:
		return CodeUnimplemented
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return CodeUnavailable
	default:
		return CodeUnknown
	}
}

// Unary executes a single unary gRPC call over HTTP/2.
func (c *Client) Unary(ctx context.Context, path string, req, resp proto.Message) error {
	payload, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("rpc: marshal request for %s: %w", path, err)
	}
	frame := EncodeFrame(payload)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.buildURL(path), bytes.NewReader(frame))
	if err != nil {
		return err
	}
	if err := c.applyHeaders(ctx, httpReq.Header); err != nil {
		return err
	}

	httpResp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer httpResp.Body.Close()

	// Read body frame (if present) before inspecting trailers, because Go populates
	// http.Response.Trailer only after resp.Body returns io.EOF.
	var frameBytes []byte
	frameBytes, readErr := ReadFrame(httpResp.Body)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		_, _ = io.Copy(io.Discard, httpResp.Body)
		if stErr := checkGRPCStatus(httpResp); stErr != nil {
			return stErr
		}
		return readErr
	}
	// Drain any remaining bytes to ensure trailers are read.
	_, _ = io.Copy(io.Discard, httpResp.Body)

	if stErr := checkGRPCStatus(httpResp); stErr != nil {
		return stErr
	}
	if errors.Is(readErr, io.EOF) {
		return nil
	}
	if resp != nil {
		if err := proto.Unmarshal(frameBytes, resp); err != nil {
			return fmt.Errorf("rpc: unmarshal response for %s: %w", path, err)
		}
	}
	return nil
}

// Stream is a full-duplex bidirectional gRPC HTTP/2 stream.
type Stream[Req, Resp proto.Message] struct {
	ctx        context.Context
	cancel     context.CancelFunc
	pw         *io.PipeWriter
	newResp    func() Resp
	sendMu     sync.Mutex
	sendClosed bool

	respReady chan struct{}
	resp      *http.Response
	doErr     error

	recvMu sync.Mutex
	closeOnce sync.Once
}

// OpenStream initiates a bidirectional HTTP/2 gRPC stream.
// Sending on the stream is immediately allowed before the server flushes response headers.
func OpenStream[Req, Resp proto.Message](
	ctx context.Context,
	c *Client,
	path string,
	newResp func() Resp,
) (*Stream[Req, Resp], error) {
	streamCtx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()

	httpReq, err := http.NewRequestWithContext(streamCtx, http.MethodPost, c.buildURL(path), pr)
	if err != nil {
		cancel()
		_ = pw.Close()
		_ = pr.Close()
		return nil, err
	}
	if err := c.applyHeaders(streamCtx, httpReq.Header); err != nil {
		cancel()
		_ = pw.Close()
		_ = pr.Close()
		return nil, err
	}

	s := &Stream[Req, Resp]{
		ctx:       streamCtx,
		cancel:    cancel,
		pw:        pw,
		newResp:   newResp,
		respReady: make(chan struct{}),
	}

	go func() {
		resp, doErr := c.httpClient.Do(httpReq)
		s.resp = resp
		s.doErr = doErr
		close(s.respReady)
	}()

	return s, nil
}

// Send writes a protobuf request message frame to the open gRPC stream.
func (s *Stream[Req, Resp]) Send(req Req) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	if s.sendClosed {
		return errors.New("rpc: stream send already closed")
	}
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-s.respReady:
		if s.doErr != nil {
			return s.doErr
		}
	default:
	}

	payload, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("rpc: marshal stream request: %w", err)
	}
	frame := EncodeFrame(payload)
	if _, err := s.pw.Write(frame); err != nil {
		select {
		case <-s.respReady:
			if s.doErr != nil {
				return s.doErr
			}
		default:
		}
		return err
	}
	return nil
}

// CloseSend half-closes the client write side of the stream (HTTP/2 END_STREAM),
// allowing the server to finish sending remaining response frames.
func (s *Stream[Req, Resp]) CloseSend() error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.sendClosed {
		return nil
	}
	s.sendClosed = true
	return s.pw.Close()
}

// Recv reads the next protobuf response message from the stream.
// Returns (zero, io.EOF) when the server ends the stream with grpc-status 0.
func (s *Stream[Req, Resp]) Recv() (Resp, error) {
	s.recvMu.Lock()
	defer s.recvMu.Unlock()

	var zero Resp
	select {
	case <-s.respReady:
	case <-s.ctx.Done():
		return zero, s.ctx.Err()
	}

	if s.doErr != nil {
		return zero, s.doErr
	}

	payload, err := ReadFrame(s.resp.Body)
	if err != nil {
		if errors.Is(err, io.EOF) {
			if stErr := checkGRPCStatus(s.resp); stErr != nil {
				return zero, stErr
			}
			return zero, io.EOF
		}
		if stErr := checkGRPCStatus(s.resp); stErr != nil {
			return zero, stErr
		}
		return zero, err
	}

	msg := s.newResp()
	if err := proto.Unmarshal(payload, msg); err != nil {
		return zero, fmt.Errorf("rpc: unmarshal stream response: %w", err)
	}
	return msg, nil
}

// ResponseHeader waits for and returns the server's HTTP response headers.
func (s *Stream[Req, Resp]) ResponseHeader() (http.Header, error) {
	select {
	case <-s.respReady:
		if s.doErr != nil {
			return nil, s.doErr
		}
		return s.resp.Header.Clone(), nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

// Close cancels the stream context, closes the send pipe, and closes the response body.
func (s *Stream[Req, Resp]) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		_ = s.CloseSend()
		go func() {
			<-s.respReady
			if s.resp != nil && s.resp.Body != nil {
				_ = s.resp.Body.Close()
			}
		}()
	})
	return nil
}
