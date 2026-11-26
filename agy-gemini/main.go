// agy-gemini: 用 Gemini Desktop 的身份在 Linux 上驱动 agy（HostBridgeService 宿主 + agy --hub 启动器）。
package main

import (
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
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	authEndpoint  = "https://accounts.google.com/o/oauth2/auth"
	tokenEndpoint = "https://oauth2.googleapis.com/token"
	redirectPath  = "/callback"
	defaultScopes = "email profile openid " +
		"https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile " +
		"https://www.googleapis.com/auth/gemini https://www.googleapis.com/auth/cloud-platform " +
		"https://www.googleapis.com/auth/aicode https://www.googleapis.com/auth/experimentsandconfigs"
)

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

func tokenExpired() bool {
	return conf.AccessToken == "" || time.Now().Add(60*time.Second).Unix() >= conf.Expiry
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

func ensureToken() (string, error) {
	mu.Lock()
	ok := !tokenExpired()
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

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	port := fs.Int("port", 0, "loopback 端口，0 为随机")
	noOpen := fs.Bool("no-open", false, "只打印 URL，不自动打开浏览器")
	fs.Parse(args)

	verifier := randB64(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://%s%s", ln.Addr().String(), redirectPath)

	q := url.Values{
		"client_id":             {conf.ClientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {conf.Scopes},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
	}
	authURL := authEndpoint + "?" + q.Encode()
	fmt.Println(authURL)
	if !*noOpen {
		_ = exec.Command("xdg-open", authURL).Start()
	}

	type result struct{ code, err string }
	ch := make(chan result, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != redirectPath {
			http.NotFound(w, r)
			return
		}
		c, e := r.URL.Query().Get("code"), r.URL.Query().Get("error")
		fmt.Fprintln(w, "login received, you can close this page.")
		ch <- result{c, e}
	})}
	go srv.Serve(ln)

	select {
	case r := <-ch:
		if r.err != "" {
			return errors.New("授权失败: " + r.err)
		}
		form := url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {r.code},
			"client_id":     {conf.ClientID},
			"client_secret": {conf.ClientSecret},
			"redirect_uri":  {redirect},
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
	case <-time.After(5 * time.Minute):
		return errors.New("等待授权超时")
	}
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	agy := fs.String("agy", "agy", "agy 可执行文件")
	port := fs.Int("port", 0, "host bridge 端口，0 为随机")
	fs.Parse(args)
	extra := fs.Args()

	if _, err := ensureToken(); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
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

	cmd := exec.Command(*agy, cmdArgs...)
	cmd.Env = append(os.Environ(), "AGY_ENABLE_HUB=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	io.WriteString(stdin, bridgeToken+"\n")
	stdin.Close()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		cmd.Process.Kill()
	}()
	return cmd.Wait()
}

func randB64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func main() {
	home, _ := os.UserHomeDir()
	defPath := filepath.Join(home, ".config", "agy-gemini", "config.json")
	cfg := flag.String("config", defPath, "配置文件路径")
	flag.Parse()

	sub := "run"
	rest := flag.Args()
	if len(rest) > 0 && (rest[0] == "login" || rest[0] == "run" || rest[0] == "token") {
		sub, rest = rest[0], rest[1:]
	}
	if err := loadConfig(*cfg); err != nil {
		conf = Config{ClientID: os.Getenv("AGY_GEMINI_CLIENT_ID"), ClientSecret: os.Getenv("AGY_GEMINI_CLIENT_SECRET"), Scopes: defaultScopes}
		path = *cfg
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
	default:
		err = cmdRun(rest)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
