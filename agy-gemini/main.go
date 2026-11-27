// agy-gemini: 用 Gemini Desktop 的身份在 Linux 上驱动 agy（HostBridgeService 宿主 + agy --hub 启动器）。
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agy-gemini/internal/connector"
	"agy-gemini/internal/rpc"
)

//go:embed assets/antigravity_state.pbtxt
var antigravityStatePbtxt []byte

//go:embed assets/auth_completion.html
var authCompletionHTML string

//go:embed assets/sparkle.svg
var sparkleSVG string

const (
	authEndpoint           = "https://accounts.google.com/o/oauth2/auth"
	tokenEndpoint          = "https://www.googleapis.com/oauth2/v4/token"
	cookieExchangeEndpoint = "https://accounts.google.com/webcredential/scopedCredentialExchange"
	redirectPath           = "/"
	// Gemini Desktop 主登录 OAuth client（secret 从 Gemini.app 静态还原，见 docs/agy-gemini-devlog.md）。
	defClientID   = "839509190550-l232s7lupkp6f57818eshd7u4sl4920h.apps.googleusercontent.com"
	defRedirect   = "http://127.0.0.1"
	defaultScopes = "openid " +
		"https://www.googleapis.com/auth/userinfo.email " +
		"https://www.googleapis.com/auth/userinfo.profile " +
		"https://www.googleapis.com/auth/assistant " +
		"https://www.googleapis.com/auth/client_channel " +
		"https://www.googleapis.com/auth/gemini " +
		"https://www.googleapis.com/auth/calendar " +
		"https://www.googleapis.com/auth/drive " +
		"https://www.googleapis.com/auth/photos.image.readonly " +
		"https://www.googleapis.com/auth/photospicker.mediaitems.readonly " +
		"https://www.googleapis.com/auth/oauth_integrations " +
		"https://www.googleapis.com/auth/experimentsandconfigs " +
		"https://www.googleapis.com/auth/cclog " +
		"https://www.googleapis.com/auth/supportcontent " +
		"https://www.googleapis.com/auth/mobile_user_preferences " +
		"https://www.googleapis.com/auth/notifications " +
		"https://www.googleapis.com/auth/cloud-platform " +
		"https://www.googleapis.com/auth/aicode " +
		"https://www.googleapis.com/auth/flexible-api"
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
	ClientID            string          `json:"client_id"`
	ClientSecret        string          `json:"client_secret"`
	RefreshToken        string          `json:"refresh_token"`
	AccessToken         string          `json:"access_token"`
	Expiry              int64           `json:"expiry"` // unix 秒
	Scopes              string          `json:"scopes,omitempty"`
	Email               string          `json:"email,omitempty"`
	GaiaID              string          `json:"gaia_id,omitempty"`
	HostedDomain        string          `json:"hosted_domain,omitempty"`
	GrantedScopes       string          `json:"granted_scopes,omitempty"`
	IsFST               bool            `json:"is_fst,omitempty"`
	SigninCookies       json.RawMessage `json:"signin_cookies,omitempty"`
	SigninCookiesExpiry int64           `json:"signin_cookies_expiry,omitempty"`
}

var (
	mu               sync.Mutex
	conf             Config
	path             string
	baseDir          string
	activeAccount    string
	defaultGeminiDir string
	explicitConfig   bool
	explicitAccount  bool
)

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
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
	return os.Rename(tmpName, target)
}

func validateAccountName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\ \t\r\n") {
		return fmt.Errorf("无效账号名 %q", name)
	}
	return nil
}

func legacyConfigPath(base string) string {
	return filepath.Join(base, "config.json")
}

func hasLegacyConfigOnly(base, name string) bool {
	if name != "default" {
		return false
	}
	accCfg := filepath.Join(base, "accounts", "default", "config.json")
	return !fileExists(accCfg) && fileExists(legacyConfigPath(base))
}

func accountConfigPath(base, name string) string {
	if hasLegacyConfigOnly(base, name) {
		return legacyConfigPath(base)
	}
	return filepath.Join(base, "accounts", name, "config.json")
}

func accountGeminiDir(base, name string) string {
	if hasLegacyConfigOnly(base, name) {
		return filepath.Join(base, "gemini")
	}
	return filepath.Join(base, "accounts", name, "gemini")
}

func activeFilePath(base string) string {
	return filepath.Join(base, "active")
}

func readActiveAccount(base string) string {
	b, err := os.ReadFile(activeFilePath(base))
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(b))
	if validateAccountName(name) != nil {
		return ""
	}
	return name
}

func writeActiveAccount(base, name string) error {
	if err := validateAccountName(name); err != nil {
		return err
	}
	return writeFileAtomic(activeFilePath(base), []byte(name+"\n"), 0o600)
}

func listAccountNames(base string) ([]string, error) {
	seen := map[string]struct{}{}
	accRoot := filepath.Join(base, "accounts")
	entries, err := os.ReadDir(accRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if validateAccountName(name) != nil {
			continue
		}
		if fileExists(filepath.Join(accRoot, name, "config.json")) {
			seen[name] = struct{}{}
		}
	}
	if fileExists(legacyConfigPath(base)) {
		if _, ok := seen["default"]; !ok {
			seen["default"] = struct{}{}
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

func resolveTarget(base, cfgFlag, accountFlag string) (accountName, cfgPath, geminiDir string, err error) {
	if cfgFlag != "" {
		return "", cfgFlag, filepath.Join(filepath.Dir(cfgFlag), "gemini"), nil
	}
	name := accountFlag
	if name == "" {
		name = os.Getenv("AGY_GEMINI_ACCOUNT")
	}
	if name == "" {
		name = readActiveAccount(base)
	}
	if name != "" {
		if err := validateAccountName(name); err != nil {
			return "", "", "", err
		}
		return name, accountConfigPath(base, name), accountGeminiDir(base, name), nil
	}
	if fileExists(legacyConfigPath(base)) {
		return "default", legacyConfigPath(base), filepath.Join(base, "gemini"), nil
	}
	return "", legacyConfigPath(base), filepath.Join(base, "gemini"), nil
}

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
	target := path
	b, _ := json.MarshalIndent(conf, "", "  ")
	mu.Unlock()
	return writeFileAtomic(target, b, 0o600)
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

func buildAuthURL(redir, verifier, state, hl, loginHint string) string {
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
	if hl != "" {
		q.Set("hl", hl)
	}
	if loginHint != "" {
		q.Set("login_hint", loginHint)
	}
	return authEndpoint + "?" + q.Encode()
}

func renderCompletionPage(ok bool, title, message string) string {
	msgHTML := ""
	if message != "" {
		msgHTML = `<p class="details">` + html.EscapeString(message) + `</p>`
	}
	btnLabel := "Close"
	if ok {
		btnLabel = "Done"
	}
	script := `<script>document.getElementById('open').addEventListener('click',function(e){e.preventDefault();window.close();});</script>`
	if ok {
		script = `<script>document.getElementById('open').addEventListener('click',function(e){e.preventDefault();window.close();});setTimeout(function(){window.close();},1500);</script>`
	}
	r := strings.NewReplacer(
		"{{SPARKLE}}", sparkleSVG,
		"{{TITLE}}", html.EscapeString(title),
		"{{MESSAGE}}", msgHTML,
		"{{RETURN_URL}}", "#",
		"{{BUTTON_LABEL}}", html.EscapeString(btnLabel),
		"{{SCRIPT}}", script,
	)
	return r.Replace(authCompletionHTML)
}

func resetLoginConfig() {
	mu.Lock()
	defer mu.Unlock()
	conf = Config{ClientID: defClientID, ClientSecret: defaultClientSecret(), Scopes: defaultScopes}
	if v := os.Getenv("AGY_GEMINI_CLIENT_ID"); v != "" {
		conf.ClientID = v
	}
	if v := os.Getenv("AGY_GEMINI_CLIENT_SECRET"); v != "" {
		conf.ClientSecret = v
	}
}

func pendingPath() string {
	if !explicitConfig && !explicitAccount && baseDir != "" {
		return filepath.Join(baseDir, "login.pending")
	}
	return path + ".pending"
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	port := fs.Int("port", 0, "loopback 端口，0 为随机")
	noOpen := fs.Bool("no-open", false, "只打印 URL，不自动打开浏览器")
	redirect := fs.String("redirect", defRedirect, "回调地址；loopback 地址走本地服务器，否则手工粘贴")
	code := fs.String("code", "", "授权后粘贴的 code 或完整回调 URL")
	scopes := fs.String("scopes", "", "覆盖 scope（空则用完整 19-scope 默认值）")
	clientID := fs.String("client-id", "", "覆盖 OAuth client_id")
	clientSecret := fs.String("client-secret", "", "覆盖 OAuth client_secret")
	hl := fs.String("hl", "", "Google 授权页语言代码（可选）")
	loginHint := fs.String("login-hint", "", "预设登录邮箱提示（可选）")
	noCookieExchange := fs.Bool("no-cookie-exchange", false, "跳过 scopedCredentialExchange")
	fs.Parse(args)

	if !explicitConfig && !explicitAccount && baseDir != "" {
		resetLoginConfig()
	}
	if *scopes != "" {
		conf.Scopes = *scopes
	} else {
		conf.Scopes = defaultScopes
	}
	if *clientID != "" {
		conf.ClientID = *clientID
	}
	if *clientSecret != "" {
		conf.ClientSecret = *clientSecret
	}

	verifier := randB64(32)
	cookieEx := !*noCookieExchange

	redir := *redirect
	if strings.HasPrefix(redir, "http://127.0.0.1") {
		listenPort := fmt.Sprintf("%d", *port)
		cbPath := redirectPath
		explicitPath := ""
		if u, err := url.Parse(redir); err == nil {
			if *port == 0 && u.Port() != "" {
				listenPort = u.Port()
			}
			if u.Path != "" {
				cbPath = u.Path
				explicitPath = u.Path
			}
		}
		ln, err := net.Listen("tcp", "127.0.0.1:"+listenPort)
		if err != nil {
			return err
		}
		defer ln.Close()
		redir = fmt.Sprintf("http://%s%s", ln.Addr().String(), explicitPath)
		return loginLoopback(ln, cbPath, redir, verifier, *hl, *loginHint, *noOpen, cookieEx)
	}
	return loginPaste(redir, verifier, *hl, *loginHint, *noOpen, *code, cookieEx)
}

// loginPaste 用于应用型 redirect（无法本地接收），由用户粘贴回调 URL 或 code。
// 首次调用只打印 URL 并把 verifier 存盘，带 --code 再次调用即可完成换票。
func loginPaste(redir, verifier, hl, loginHint string, noOpen bool, code string, cookieEx bool) error {
	pend := pendingPath()
	if code == "" {
		var st struct{ Verifier, Redirect string }
		if b, err := os.ReadFile(pend); err == nil && json.Unmarshal(b, &st) == nil && st.Verifier != "" {
			verifier = st.Verifier
		}
	}
	authURL := buildAuthURL(redir, verifier, "", hl, loginHint)
	fmt.Println(authURL)
	if code == "" {
		b, _ := json.Marshal(struct{ Verifier, Redirect string }{verifier, redir})
		_ = writeFileAtomic(pend, b, 0o600)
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
	if err := exchangeCode(code, redir, verifier, cookieEx); err != nil {
		return err
	}
	_ = os.Remove(pend)
	return nil
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func loginLoopback(ln net.Listener, cbPath, redir, verifier, hl, loginHint string, noOpen, cookieEx bool) error {
	state := randB64(16)
	authURL := buildAuthURL(redir, verifier, state, hl, loginHint)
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
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, renderCompletionPage(false, "Sign-in failed", "Authorization failed. Server did not provide correct value for state param."))
			return
		}
		c, e := r.URL.Query().Get("code"), r.URL.Query().Get("error")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if e != "" {
			io.WriteString(w, renderCompletionPage(false, "Sign-in failed", "Error was received: "+e))
		} else {
			io.WriteString(w, renderCompletionPage(true, "You're signed in", "You can close this tab and return to your terminal."))
		}
		ch <- result{c, e}
	})}
	defer srv.Close()
	go srv.Serve(ln)

	select {
	case r := <-ch:
		if r.err != "" {
			return errors.New("授权失败: " + r.err)
		}
		return exchangeCode(r.code, redir, verifier, cookieEx)
	case <-time.After(5 * time.Minute):
		return errors.New("等待授权超时")
	}
}

func decodeIDTokenClaims(idToken string) (sub, email, hd string) {
	parts := strings.Split(idToken, ".")
	if len(parts) < 2 {
		return "", "", ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", ""
	}
	var claims struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
		HD    string `json:"hd"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return "", "", ""
	}
	return claims.Sub, claims.Email, claims.HD
}

func stripXSSIPrefix(b []byte) []byte {
	b = bytes.TrimSpace(b)
	for _, pfx := range [][]byte{[]byte(")]}'\n"), []byte(")]}'\r\n"), []byte(")]}'")} {
		if bytes.HasPrefix(b, pfx) {
			return bytes.TrimSpace(b[len(pfx):])
		}
	}
	return b
}

func exchangeSigninCookies() (int, []string, error) {
	mu.Lock()
	rt := conf.RefreshToken
	mu.Unlock()
	if rt == "" {
		return 0, nil, errors.New("缺少 refresh_token，无法交换登录 cookie")
	}

	form := url.Values{"refresh_token": {rt}}
	resp, err := http.PostForm(cookieExchangeEndpoint, form)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return 0, nil, fmt.Errorf("cookie 交换失败 %d: %s", resp.StatusCode, strings.TrimSpace(string(stripXSSIPrefix(body))))
	}

	clean := stripXSSIPrefix(body)
	var cr struct {
		Cookies []struct {
			Domain string `json:"domain"`
		} `json:"cookies"`
		ExpMs     json.Number `json:"signin_cookies_expiration_time_ms"`
		ExpiresIn int64       `json:"expires_in"`
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(clean, &top); err != nil {
		return 0, nil, fmt.Errorf("解析 cookie 响应失败: %w", err)
	}
	_ = json.Unmarshal(clean, &cr)

	domainSet := map[string]struct{}{}
	for _, ck := range cr.Cookies {
		if ck.Domain != "" {
			domainSet[ck.Domain] = struct{}{}
		}
	}
	domains := make([]string, 0, len(domainSet))
	for d := range domainSet {
		domains = append(domains, d)
	}
	sort.Strings(domains)

	var expUnix int64
	if ms, err := cr.ExpMs.Int64(); err == nil && ms > 0 {
		expUnix = ms / 1000
	} else if cr.ExpiresIn > 0 {
		expUnix = time.Now().Unix() + cr.ExpiresIn
	}

	mu.Lock()
	conf.IsFST = true
	if rawCookies, ok := top["cookies"]; ok {
		conf.SigninCookies = rawCookies
	}
	if expUnix > 0 {
		conf.SigninCookiesExpiry = expUnix
	}
	mu.Unlock()

	if err := saveConfig(); err != nil {
		return 0, nil, err
	}
	return len(cr.Cookies), domains, nil
}

func exchangeCode(code, redir, verifier string, cookieEx bool) error {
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
		Scope        string `json:"scope"`
		IDToken      string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &tr); err != nil {
		return err
	}
	sub, email, hd := decodeIDTokenClaims(tr.IDToken)

	mu.Lock()
	conf.AccessToken = tr.AccessToken
	conf.Expiry = time.Now().Unix() + tr.ExpiresIn
	if tr.RefreshToken != "" {
		conf.RefreshToken = tr.RefreshToken
	}
	if tr.Scope != "" {
		conf.GrantedScopes = tr.Scope
	}
	if sub != "" {
		conf.GaiaID = sub
	}
	if email != "" {
		conf.Email = email
	}
	if hd != "" {
		conf.HostedDomain = hd
	}
	targetName := activeAccount
	if !explicitConfig && baseDir != "" {
		if !explicitAccount {
			if conf.Email != "" && validateAccountName(conf.Email) == nil {
				targetName = conf.Email
			} else {
				targetName = "default"
			}
			activeAccount = targetName
			path = filepath.Join(baseDir, "accounts", targetName, "config.json")
			defaultGeminiDir = filepath.Join(baseDir, "accounts", targetName, "gemini")
		} else if targetName != "" {
			path = accountConfigPath(baseDir, targetName)
			defaultGeminiDir = accountGeminiDir(baseDir, targetName)
		}
	}
	savedPath := path
	mu.Unlock()

	if err := saveConfig(); err != nil {
		return err
	}
	if !explicitConfig && baseDir != "" && targetName != "" {
		if err := writeActiveAccount(baseDir, targetName); err != nil {
			return err
		}
		fmt.Printf("已保存账号 %s 凭据到 %s\n", targetName, savedPath)
	} else {
		fmt.Printf("已保存凭据到 %s\n", savedPath)
	}

	if cookieEx && conf.RefreshToken != "" {
		if n, domains, err := exchangeSigninCookies(); err != nil {
			fmt.Fprintf(os.Stderr, "[argo] scopedCredentialExchange 跳过/失败: %v\n", err)
		} else {
			fmt.Printf("已交换登录 Cookie（%d 个，域名: %s）\n", n, strings.Join(domains, ","))
		}
	}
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

func parseGlobalArgs(args []string) (cfgFlag, accountFlag, sub string, rest []string, err error) {
	i := 0
	for i < len(args) {
		if val, next, ok, ferr := matchFlagOpt(args, i, "config"); ok {
			if ferr != nil {
				return "", "", "", nil, ferr
			}
			cfgFlag = val
			i = next + 1
			continue
		}
		if val, next, ok, ferr := matchFlagOpt(args, i, "account"); ok {
			if ferr != nil {
				return "", "", "", nil, ferr
			}
			accountFlag = val
			i = next + 1
			continue
		}
		if val, next, ok, ferr := matchFlagOpt(args, i, "a"); ok {
			if ferr != nil {
				return "", "", "", nil, ferr
			}
			accountFlag = val
			i = next + 1
			continue
		}
		break
	}
	rest = append([]string(nil), args[i:]...)
	sub = "cli"
	if len(rest) > 0 {
		switch rest[0] {
		case "login", "cli", "hub", "connector", "token", "cookies", "accounts", "use", "remove":
			sub, rest = rest[0], rest[1:]
		case "run":
			sub, rest = "cli", rest[1:]
		case "account", "ls":
			sub, rest = "accounts", rest[1:]
		case "switch":
			sub, rest = "use", rest[1:]
		case "rm", "logout":
			sub, rest = "remove", rest[1:]
		case "help", "-h", "--help":
			sub, rest = "help", rest[1:]
		}
	}
	return cfgFlag, accountFlag, sub, rest, nil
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

func hasFlag(args []string, name string) bool {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if _, _, ok, _ := matchFlagOpt(args, i, name); ok {
			return true
		}
	}
	return false
}

func seedOnboardingState(targetPath string) error {
	if _, err := os.Stat(targetPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return err
	}
	return os.WriteFile(targetPath, antigravityStatePbtxt, 0o600)
}

func syncCLITokenFiles(geminiDir, access, refresh string, expiry int64, email string) error {
	cliDir := filepath.Join(geminiDir, "antigravity-cli")
	cacheDir := filepath.Join(cliDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	if err := seedOnboardingState(filepath.Join(cliDir, "antigravity_state.pbtxt")); err != nil {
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
		AuthMethod   string `json:"auth_method"`
		IDTokenEmail string `json:"id_token_email,omitempty"`
	}
	payload.Token.AccessToken = access
	payload.Token.TokenType = "Bearer"
	payload.Token.RefreshToken = refresh
	payload.Token.Expiry = time.Unix(expiry, 0).UTC().Format(time.RFC3339)
	payload.AuthMethod = "consumer"
	payload.IDTokenEmail = email

	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	return writeFileAtomic(filepath.Join(cliDir, "antigravity-oauth-token"), data, 0o600)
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

func snapshotCreds() (access, refresh string, expiry int64, email string) {
	mu.Lock()
	defer mu.Unlock()
	return conf.AccessToken, conf.RefreshToken, conf.Expiry, conf.Email
}

func currentGeminiDir() string {
	mu.Lock()
	defer mu.Unlock()
	if defaultGeminiDir != "" {
		return defaultGeminiDir
	}
	return filepath.Join(filepath.Dir(path), "gemini")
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
		geminiDir = currentGeminiDir()
		cmdArgs = append(cmdArgs, "--gemini_dir="+geminiDir)
	}
	cmdArgs = append(cmdArgs, extra...)

	access, refresh, expiry, email := snapshotCreds()
	if err := syncCLITokenFiles(geminiDir, access, refresh, expiry, email); err != nil {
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
					a, r, e, em := snapshotCreds()
					if err := syncCLITokenFiles(geminiDir, a, r, e, em); err == nil {
						lastSync = time.Now()
					}
					continue
				}
				if time.Since(lastSync) >= 15*time.Minute {
					a, r, e, em := snapshotCreds()
					if err := syncCLITokenFiles(geminiDir, a, r, e, em); err == nil {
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

	geminiDir, hasDir := extractGeminiDir(extra)
	if !hasDir {
		geminiDir = currentGeminiDir()
	}
	if err := seedOnboardingState(filepath.Join(geminiDir, "antigravity", "antigravity_state.pbtxt")); err != nil {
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
		"--use_host_auth",
		"--host_bridge_url=http://" + ln.Addr().String(),
		"--read_host_bridge_token_from_stdin",
	}
	if !hasFlag(extra, "app_data_dir") {
		cmdArgs = append(cmdArgs, "--app_data_dir=antigravity")
	}
	if !hasDir {
		cmdArgs = append(cmdArgs, "--gemini_dir="+geminiDir)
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

func cmdConnector(args []string) error {
	fs := flag.NewFlagSet("connector", flag.ContinueOnError)
	listenAddr := fs.String("listen", "127.0.0.1:0", "loopback 监听地址")
	deviceID := fs.String("device-id", "", "设备 UUID（默认按 machine-id 派生）")
	deviceName := fs.String("device-name", "", "设备名称（默认主机名）")
	accountOpt := fs.String("account", "", "指定使用的账号名（可选）")
	endpoint := fs.String("endpoint", rpc.DefaultEndpoint, "Robin/Notify gRPC 端点 URL")
	mockCloud := fs.Bool("mock-cloud", false, "启用进程内离线 MockCloudServer（零外网请求）")
	noRegister := fs.Bool("no-register", false, "跳过启动时 RegisterDevice RPC")
	foldersFile := fs.String("folders-file", "", "connected_folders.json 路径")
	mcpConfig := fs.String("mcp-config", "", "mcp_config.json 路径")
	token := fs.String("token", "", "HTTP/SSE Bearer Token（默认随机 32 字节 hex）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var accountEmail string
	var tokProvider rpc.TokenProvider

	if *mockCloud {
		accountEmail = "offline@mock.local"
	} else {
		if *accountOpt != "" && !explicitConfig && baseDir != "" {
			accName, cfgP, gemD, err := resolveTarget(baseDir, "", *accountOpt)
			if err != nil {
				return err
			}
			activeAccount = accName
			defaultGeminiDir = gemD
			if err := loadConfig(cfgP); err != nil {
				return fmt.Errorf("加载账号 %q 配置失败: %w", *accountOpt, err)
			}
		}
		mu.Lock()
		accountEmail = conf.Email
		mu.Unlock()
		if accountEmail == "" {
			accountEmail = activeAccount
		}
		tokProvider = func(_ context.Context) (string, error) {
			return ensureToken()
		}
	}

	srv, err := connector.New(connector.Config{
		ListenAddr:    *listenAddr,
		BearerToken:   *token,
		DeviceID:      *deviceID,
		DeviceName:    *deviceName,
		AccountEmail:  accountEmail,
		Endpoint:      *endpoint,
		MockCloud:     *mockCloud,
		NoRegister:    *noRegister,
		FoldersFile:   *foldersFile,
		MCPConfig:     *mcpConfig,
		TokenProvider: tokProvider,
	})
	if err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		_ = srv.Close()
		return err
	}
	defer srv.Close()

	readyBytes, err := json.Marshal(srv.Ready())
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(append(readyBytes, '\n')); err != nil {
		return err
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	<-sigCh
	return srv.Close()
}

func cmdCookies() error {
	if err := ensureLoggedIn(); err != nil {
		return err
	}
	n, domains, err := exchangeSigninCookies()
	if err != nil {
		return err
	}
	mu.Lock()
	exp := conf.SigninCookiesExpiry
	fst := conf.IsFST
	mu.Unlock()
	expStr := ""
	if exp > 0 {
		expStr = time.Unix(exp, 0).UTC().Format(time.RFC3339)
	}
	fmt.Printf("is_fst=%v cookies=%d domains=%v expiry=%s\n", fst, n, domains, expStr)
	return nil
}

func tokenStatusLabel(c Config) string {
	if c.RefreshToken == "" && c.AccessToken == "" {
		return "empty"
	}
	if c.AccessToken != "" && time.Now().Unix() < c.Expiry {
		return "valid"
	}
	if c.RefreshToken != "" {
		return "refreshable"
	}
	return "expired"
}

func cmdAccounts() error {
	if explicitConfig {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var c Config
		if err := json.Unmarshal(b, &c); err != nil {
			return err
		}
		fmt.Printf("* %s\temail=%s\tfst=%v\tstatus=%s\n", path, c.Email, c.IsFST, tokenStatusLabel(c))
		return nil
	}
	names, err := listAccountNames(baseDir)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		fmt.Println("暂无已保存账号，请运行 `agy-gemini login` 登录")
		return nil
	}
	cur := activeAccount
	if cur == "" {
		cur = readActiveAccount(baseDir)
	}
	if cur == "" && fileExists(legacyConfigPath(baseDir)) {
		cur = "default"
	}
	for _, name := range names {
		p := accountConfigPath(baseDir, name)
		var c Config
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &c)
		}
		mark := " "
		if name == cur {
			mark = "*"
		}
		email := c.Email
		if email == "" {
			email = "-"
		}
		fmt.Printf("%s %s\temail=%s\tfst=%v\tstatus=%s\n", mark, name, email, c.IsFST, tokenStatusLabel(c))
	}
	return nil
}

func cmdUse(args []string) error {
	if explicitConfig {
		return errors.New("指定了 --config 时不支持切换账号")
	}
	target := ""
	if len(args) > 0 {
		target = args[0]
	} else if explicitAccount {
		target = activeAccount
	}
	if err := validateAccountName(target); err != nil {
		return fmt.Errorf("请指定要切换的账号名: %w", err)
	}
	if !fileExists(accountConfigPath(baseDir, target)) {
		return fmt.Errorf("账号 %q 不存在", target)
	}
	if err := writeActiveAccount(baseDir, target); err != nil {
		return err
	}
	fmt.Printf("已切换默认账号为: %s\n", target)
	return nil
}

func cmdRemove(args []string) error {
	if explicitConfig {
		if err := os.Remove(path); err != nil {
			return err
		}
		fmt.Printf("已删除配置文件 %s\n", path)
		return nil
	}
	target := ""
	if len(args) > 0 {
		target = args[0]
	} else {
		target = activeAccount
	}
	if err := validateAccountName(target); err != nil {
		return fmt.Errorf("请指定要删除的账号名: %w", err)
	}

	cfgPath := accountConfigPath(baseDir, target)
	if !fileExists(cfgPath) {
		return fmt.Errorf("账号 %q 不存在", target)
	}
	if cfgPath == legacyConfigPath(baseDir) {
		if err := os.Remove(cfgPath); err != nil {
			return err
		}
	} else {
		if err := os.RemoveAll(filepath.Join(baseDir, "accounts", target)); err != nil {
			return err
		}
	}

	if readActiveAccount(baseDir) == target {
		names, err := listAccountNames(baseDir)
		if err == nil && len(names) > 0 {
			_ = writeActiveAccount(baseDir, names[0])
		} else {
			_ = os.Remove(activeFilePath(baseDir))
		}
	}
	fmt.Printf("已删除账号: %s\n", target)
	return nil
}

func printHelp(w io.Writer) {
	const helpText = `agy-gemini - 使用 Gemini Desktop 登录身份在 Linux 上驱动原生 agy

用法:
  agy-gemini [全局选项] [子命令] [参数...]

全局选项:
  -a, --account <name>   指定使用的账号名称（覆盖 active 与 AGY_GEMINI_ACCOUNT）
      --config <path>    使用指定单文件配置路径（关闭多账号自动分目录模式）

子命令:
  cli [agy参数...]       默认子命令，直接拉起原生 agy CLI（TUI / -p / models 等；别名: run）
  hub [agy参数...]       拉起 agy --hub WebUI（通过本地 HostBridge ConnectRPC 供票）
  connector [选项]       启动本地 HTTP/SSE Connector 守护进程（支持 --mock-cloud 离线模式）
  login [登录选项]       走 Gemini Desktop 完整 19-scope FST 登录并交换登录 Cookie
  accounts               列出所有已保存账号（别名: account, ls）
  use <name>             切换默认激活账号（别名: switch）
  remove [name]          删除指定或当前账号及其隔离数据目录（别名: rm, logout）
  token                  打印当前账号有效 access_token（过期自动刷新）
  cookies                刷新并查看当前账号的登录 Cookie 脱敏摘要
  help, -h, --help       显示本帮助信息

cli / hub 包装器选项:
  --agy <path>           指定 agy 可执行文件路径（默认 "agy"）
  --port <port>          仅 hub 模式：HostBridge 监听端口（默认随机）
  --                     后续所有参数原样透传给 agy（未识别参数也会自动透传，如 --hub-port 4401）

login 选项:
  --port <port>          loopback 监听端口（默认随机）
  --no-open              只打印授权 URL，不自动调用 xdg-open
  --redirect <uri>       回调地址（默认 http://127.0.0.1；非 loopback 时走粘贴回调）
  --code <url|code>      粘贴模式下的回调 URL 或授权码
  --scopes <scopes>      覆盖请求的 OAuth scope（默认完整 19 个 Gemini Desktop scope）
  --client-id <id>       覆盖 OAuth client_id
  --client-secret <sec>  覆盖 OAuth client_secret
  --hl <lang>            Google 登录页语言代码
  --login-hint <email>   预设 Google 登录邮箱提示
  --no-cookie-exchange   仅换取 OAuth token，跳过 scopedCredentialExchange

环境变量:
  AGY_GEMINI_ACCOUNT        默认账号名（优先级低于 -a/--account，高于 active 文件）
  AGY_GEMINI_CLIENT_ID      覆盖配置中的 OAuth client_id
  AGY_GEMINI_CLIENT_SECRET  覆盖配置中的 OAuth client_secret

多账号存储与隔离（默认根目录 ~/.config/agy-gemini）:
  active                          当前默认激活账号名
  accounts/<name>/config.json     账号独立 OAuth/FST/Cookie 凭据（0600，原子写入）
  accounts/<name>/gemini/         账号专属 --gemini_dir，支持多账号同时并发运行而不冲突
  config.json + gemini/           兼容旧版单账号配置（识别为 default，不与 ~/.gemini 冲突）

常用示例:
  agy-gemini login                          # 浏览器登录并按 email 自动保存为独立账号
  agy-gemini -a work login                  # 显式保存为 work 账号并设为默认
  agy-gemini accounts                       # 查看所有已登录账号（* 为当前默认）
  agy-gemini use work                       # 切换默认账号为 work
  agy-gemini                                # 直接进入当前默认账号的 agy TUI
  agy-gemini -p "hi"                        # 非交互单次提问
  agy-gemini models                         # 查看可用模型列表
  agy-gemini -a work -p "hi"                # 临时指定 work 账号运行（可多终端并行）
  agy-gemini -a work hub --hub-port 4401    # 为 work 账号启动独立端口的 WebUI Hub
  agy-gemini remove work                    # 删除 work 账号
`
	io.WriteString(w, helpText)
}

func randB64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func main() {
	home, _ := os.UserHomeDir()
	baseDir = filepath.Join(home, ".config", "agy-gemini")
	cfgFlag, accountFlag, sub, rest, err := parseGlobalArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if sub == "help" {
		printHelp(os.Stdout)
		return
	}
	explicitConfig = cfgFlag != ""
	explicitAccount = accountFlag != ""

	var cfgPath string
	activeAccount, cfgPath, defaultGeminiDir, err = resolveTarget(baseDir, cfgFlag, accountFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	skipConfigLoad := false
	if sub == "connector" {
		for _, a := range rest {
			if a == "--mock-cloud" || a == "-mock-cloud" || a == "--mock-cloud=true" || a == "-mock-cloud=true" {
				skipConfigLoad = true
				break
			}
		}
	}

	if !skipConfigLoad {
		if err := loadConfig(cfgPath); err != nil {
			conf = Config{ClientID: defClientID, ClientSecret: defaultClientSecret(), Scopes: defaultScopes}
			path = cfgPath
		}
	}
	if v := os.Getenv("AGY_GEMINI_CLIENT_ID"); v != "" {
		conf.ClientID = v
	}
	if v := os.Getenv("AGY_GEMINI_CLIENT_SECRET"); v != "" {
		conf.ClientSecret = v
	}

	switch sub {
	case "login":
		err = cmdLogin(rest)
	case "token":
		var t string
		t, err = ensureToken()
		if err == nil {
			fmt.Println(t)
		}
	case "cookies":
		err = cmdCookies()
	case "accounts":
		err = cmdAccounts()
	case "use":
		err = cmdUse(rest)
	case "remove":
		err = cmdRemove(rest)
	case "hub":
		err = cmdHub(rest)
	case "connector":
		err = cmdConnector(rest)
	default:
		err = cmdCLI(rest)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
