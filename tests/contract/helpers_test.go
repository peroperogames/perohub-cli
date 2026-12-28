package contract_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peroperogames/perohub-cli/internal/auth"
	"github.com/peroperogames/perohub-cli/internal/cli"
	"github.com/peroperogames/perohub-cli/internal/config"
)

func makeTestJWT(userID, nickName, sid, jti string, issuedAt, expiresAt int64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	claims := map[string]any{
		"ID":       userID,
		"NickName": nickName,
		"RoleList": []string{"member"},
		"login_at": issuedAt,
		"sid":      sid,
		"jti":      jti,
		"iat":      issuedAt,
		"exp":      expiresAt,
	}
	payloadBytes, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	return header + "." + payload + ".testsignature"
}

type testEnv struct {
	t          *testing.T
	configDir  string
	credDir    string
	profile    config.Profile
	httpClient *http.Client
}

func setupTestEnv(t *testing.T, hostOrigin, peroUserURL, legacyCreateBase, legacyTaskBase string) *testEnv {
	t.Helper()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	credDir := filepath.Join(root, "credentials")

	prof := config.Profile{
		Name:                   "test",
		HostWebOrigin:          hostOrigin,
		PeroUserURL:            peroUserURL,
		FeishuAppID:            config.DefaultFeishuAppID,
		FeishuAuthorizationURL: config.DefaultFeishuAuthURL,
		CLIRedirectURI:         "http://127.0.0.1:0/callback",
		RemoteCallbackURL:      "https://perohub.peropero.net/cli-auth/callback",
		DeployedModules:        []string{"admin", "createhub", "data", "finance", "hr", "partner", "personal", "resource", "task"},
		ServiceBases: map[string]string{
			string(config.TargetLegacyCreateHub): legacyCreateBase,
			string(config.TargetLegacyTask):      legacyTaskBase,
			string(config.TargetLegacyPartner):   legacyTaskBase,
			string(config.TargetLegacyMusic):     legacyCreateBase,
		},
		AllowedDownloadHosts: []string{"127.0.0.1", "localhost", "peropero.net", "myqcloud.com"},
		Pinned:               true,
		AllowInsecureHTTP:    true,
	}
	cfg := config.DefaultConfig()
	cfg.Profiles["test"] = prof
	if err := config.Save(cfgDir, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	return &testEnv{
		t:         t,
		configDir: cfgDir,
		credDir:   credDir,
		profile:   prof,
	}
}

func (e *testEnv) seedCredential(account, userID, displayName, sid, jti string, issuedAt, expiresAt int64) *auth.StoredCredential {
	e.t.Helper()
	store := auth.NewCredentialStore(e.credDir)
	cred := &auth.StoredCredential{
		Account:     account,
		UserID:      userID,
		DisplayName: displayName,
		Source:      auth.SourceFromProfile(e.profile),
		Token:       makeTestJWT(userID, displayName, sid, jti, issuedAt, expiresAt),
		SID:         sid,
		JTI:         jti,
		Generation:  1,
		LoginAt:     issuedAt,
		IssuedAt:    issuedAt,
		ExpiresAt:   expiresAt,
	}
	if err := store.Save(cred); err != nil {
		e.t.Fatalf("seed credential: %v", err)
	}
	return cred
}

func (e *testEnv) runCLI(stdin string, args ...string) (exitCode int, stdout string, stderr string) {
	e.t.Helper()
	var outBuf, errBuf bytes.Buffer
	fullArgs := append([]string{
		"--profile", e.profile.Name,
		"--config-dir", e.configDir,
		"--credential-dir", e.credDir,
	}, args...)
	code := cli.ExecuteWithDeps(context.Background(), fullArgs, cli.Deps{
		Stdin:        strings.NewReader(stdin),
		Stdout:       &outBuf,
		Stderr:       &errBuf,
		HTTPClient:   e.httpClient,
		DownloadHTTP: e.httpClient,
	})
	return code, outBuf.String(), errBuf.String()
}

func decodeMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal JSON failed: %v\nraw:\n%s", err, raw)
	}
	return m
}

func nowUnix() int64 { return time.Now().Unix() }

func writeRawFile(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
