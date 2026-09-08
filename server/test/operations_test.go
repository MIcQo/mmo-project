package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mmo/server/internal/anticheat"
	"mmo/server/internal/protocol"
)

func TestGMCommandsInGame(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	userNorm := "opnorm" + suffix
	charNorm := "OpNorm" + suffix
	userGM := "opgm" + suffix
	charGM := "OpGm" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username LIKE 'op%'`)
	})

	// 1. Non-GM player logs in and enters world
	cN := Dial(t, srv.Addr)
	cN.Send(&protocol.CreateAccount{Username: userNorm, Password: "password123"})
	cN.AwaitOp(protocol.OpCreateAccountResult)
	cN.Send(&protocol.Login{Username: userNorm, Password: "password123"})
	cN.AwaitOp(protocol.OpLoginResult)
	cN.Send(&protocol.CreateCharacter{Name: charNorm, Appearance: 0, Empire: 1})
	cN.AwaitOp(protocol.OpCreateCharacterResult)
	listN := awaitPopulatedCharList(cN)
	cN.Send(&protocol.CharSelect{CharID: listN.Chars[0].ID})
	cN.AwaitOp(protocol.OpEnterWorld)
	cN.AwaitOp(protocol.OpInventory)

	// Non-GM attempts GM command -> must be rejected
	cN.Send(&protocol.GMCommand{Command: "/gold 50000"})
	resN := cN.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if resN.OK {
		t.Fatalf("expected non-GM /gold to fail, got success: %s", resN.Message)
	}

	// 2. Create GM account and character, promote in database
	cG := Dial(t, srv.Addr)
	cG.Send(&protocol.CreateAccount{Username: userGM, Password: "password123"})
	cG.AwaitOp(protocol.OpCreateAccountResult)
	cG.Send(&protocol.Login{Username: userGM, Password: "password123"})
	cG.AwaitOp(protocol.OpLoginResult)
	cG.Send(&protocol.CreateCharacter{Name: charGM, Appearance: 0, Empire: 1})
	cG.AwaitOp(protocol.OpCreateCharacterResult)
	listG := awaitPopulatedCharList(cG)
	gmCharID := listG.Chars[0].ID

	// Promote account and character in database
	if _, err := pool.Exec(ctx, `UPDATE accounts SET is_gm = TRUE WHERE username = $1`, userGM); err != nil {
		t.Fatalf("promote GM account: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE characters SET is_gm = TRUE WHERE id = $1`, gmCharID); err != nil {
		t.Fatalf("promote GM character: %v", err)
	}

	cG.Send(&protocol.CharSelect{CharID: gmCharID})
	cG.AwaitOp(protocol.OpEnterWorld)
	cG.AwaitOp(protocol.OpInventory)

	// 3. Test /gold
	cG.Send(&protocol.GMCommand{Command: "/gold 50000"})
	resG := cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /gold failed: %s", resG.Message)
	}
	cG.Await("GoldUpdate with gold", func(p protocol.Packet) bool {
		v, ok := p.(*protocol.GoldUpdate)
		return ok && v.Gold >= 50000
	})

	// 4. Test /level
	cG.Send(&protocol.GMCommand{Command: "/level 30"})
	resG = cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /level failed: %s", resG.Message)
	}
	cG.Await("StatusUpdate with level 30", func(p protocol.Packet) bool {
		v, ok := p.(*protocol.StatusUpdate)
		return ok && v.Level == 30
	})

	// 5. Test /item
	cG.Send(&protocol.GMCommand{Command: "/item 104 1"})
	resG = cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /item failed: %s", resG.Message)
	}
	cG.Await("ItemAdd with item 104", func(p protocol.Packet) bool {
		add, ok := p.(*protocol.ItemAdd)
		return ok && add.Vnum == 104
	})

	// 6. Test /sethorse
	cG.Send(&protocol.GMCommand{Command: "/sethorse 11"})
	resG = cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /sethorse failed: %s", resG.Message)
	}
	cG.Await("MountUpdate with horse level 11", func(p protocol.Packet) bool {
		h, ok := p.(*protocol.MountUpdate)
		return ok && h.HorseLevel == 11
	})

	// 7. Test /m (spawn mob 1001)
	cG.Send(&protocol.GMCommand{Command: "/m 1001 1"})
	resG = cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /m failed: %s", resG.Message)
	}
	cG.Await("Spawn of spawned mob 1001", func(p protocol.Packet) bool {
		s, ok := p.(*protocol.Spawn)
		return ok && s.Kind == protocol.EntityKindMob && s.Vnum == 1001
	})

	// 8. Test /notice
	cG.Send(&protocol.GMCommand{Command: "/notice Welcome to Operations Test"})
	resG = cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /notice failed: %s", resG.Message)
	}
	cN.Await("ChatBroadcast notice on regular player", func(p protocol.Packet) bool {
		m, ok := p.(*protocol.ChatBroadcast)
		return ok && m.Type == protocol.ChatTypeNotice && strings.Contains(m.Message, "Welcome to Operations Test")
	})
	cG.Await("ChatBroadcast notice on GM", func(p protocol.Packet) bool {
		m, ok := p.(*protocol.ChatBroadcast)
		return ok && m.Type == protocol.ChatTypeNotice && strings.Contains(m.Message, "Welcome to Operations Test")
	})

	// 9. Test /warp
	cG.Send(&protocol.GMCommand{Command: "/warp 120 120"})
	resG = cG.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resG.OK {
		t.Fatalf("GM /warp failed: %s", resG.Message)
	}
	corr := cG.AwaitOp(protocol.OpMoveCorrect).(*protocol.MoveCorrect)
	if corr.X != 120 || corr.Y != 120 {
		t.Fatalf("GM /warp pos = (%.1f, %.1f), want (120, 120)", corr.X, corr.Y)
	}
}

func TestAntiCheatTelemetry(t *testing.T) {
	adminPort := freeTCPPort(t)
	adminAddr := fmt.Sprintf("127.0.0.1:%d", adminPort)

	srv := StartServerWithEnv(t,
		"MMO_ADMIN_ADDR="+adminAddr,
		"MMO_ADMIN_USER=admin",
		"MMO_ADMIN_PASS=admin",
	)
	_ = srv

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "cheat" + suffix
	char := "Cheat" + suffix

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: char, Appearance: 0, Empire: 1})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	c.Send(&protocol.CharSelect{CharID: list.Chars[0].ID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)

	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}

	// Send an extreme leap (>25 tiles away across walkable land)
	p.step(t, p.x+35.0, p.y)
	c.AwaitOp(protocol.OpMoveCorrect)

	// Check that anti-cheat tracker captured violations via Admin API
	httpClient := &http.Client{Timeout: 2 * time.Second}
	alertsURL := fmt.Sprintf("http://%s/api/anticheat/alerts", adminAddr)
	var alerts []anticheat.Alert
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodGet, alertsURL, nil)
		req.Header.Set("Authorization", basicAuthHeader("admin", "admin"))
		resp, err := httpClient.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			var list []anticheat.Alert
			if err := json.NewDecoder(resp.Body).Decode(&list); err == nil && len(list) > 0 {
				_ = resp.Body.Close()
				alerts = list
				break
			}
			_ = resp.Body.Close()
		}
		time.Sleep(50 * time.Millisecond)
	}

	if len(alerts) == 0 {
		t.Fatal("expected at least one anticheat alert in ring buffer, got none")
	}
	found := false
	for _, a := range alerts {
		if a.Name == char {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected anticheat alert for char %s, alerts: %+v", char, alerts)
	}
}

func TestMultiProcessAuthGameSplit(t *testing.T) {
	authSrv := StartServerWithMode(t, "auth")
	gameSrv := StartServerWithMode(t, "game")

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "split" + suffix
	char := "Split" + suffix

	// 1. Authenticate against Auth server
	cAuth := Dial(t, authSrv.Addr)
	cAuth.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	cAuth.AwaitOp(protocol.OpCreateAccountResult)

	cAuth.Send(&protocol.Login{Username: user, Password: "password123"})
	loginRes := cAuth.AwaitOp(protocol.OpLoginResult).(*protocol.LoginResult)
	if !loginRes.OK {
		t.Fatalf("auth server login failed: %s", loginRes.Reason)
	}
	if loginRes.Token == "" {
		t.Fatal("auth server login did not return a session token ticket")
	}
	cAuth.Close()

	// 2. Connect to Game server with TokenLogin
	cGame := Dial(t, gameSrv.Addr)
	cGame.Send(&protocol.TokenLogin{Token: loginRes.Token})
	tokenRes := cGame.AwaitOp(protocol.OpLoginResult).(*protocol.LoginResult)
	if !tokenRes.OK {
		t.Fatalf("game server TokenLogin failed: %s", tokenRes.Reason)
	}

	// 3. Create character and enter world on Game server
	cGame.Send(&protocol.CreateCharacter{Name: char, Appearance: 0, Empire: 1})
	cGame.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(cGame)
	if len(list.Chars) == 0 {
		t.Fatal("expected populated charlist from game server")
	}

	cGame.Send(&protocol.CharSelect{CharID: list.Chars[0].ID})
	enter := cGame.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter.SelfID == 0 {
		t.Fatal("game server EnterWorld returned entity ID 0")
	}
	cGame.AwaitOp(protocol.OpInventory)
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func basicAuthHeader(u, p string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(u+":"+p))
}

func TestAdminWebAPI(t *testing.T) {
	adminPort := freeTCPPort(t)
	adminAddr := fmt.Sprintf("127.0.0.1:%d", adminPort)

	srv := StartServerWithEnv(t,
		"MMO_ADMIN_ADDR="+adminAddr,
		"MMO_ADMIN_USER=testadmin",
		"MMO_ADMIN_PASS=testsecret",
	)
	_ = srv

	baseURL := fmt.Sprintf("http://%s", adminAddr)

	// Wait for admin server to start listening
	client := &http.Client{Timeout: 2 * time.Second}
	ready := false
	for i := 0; i < 50; i++ {
		req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/status", nil)
		req.Header.Set("Authorization", basicAuthHeader("testadmin", "testsecret"))
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("admin server at %s did not become ready", baseURL)
	}

	// 1. Unauthorized request without credentials
	resp, err := client.Get(baseURL + "/api/status")
	if err != nil {
		t.Fatalf("get status: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", resp.StatusCode)
	}

	// 2. Authorized GET /api/status
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/status", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "testsecret"))
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("get status: %v", err)
	}
	var statusData map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&statusData); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode status: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	if _, ok := statusData["uptime_seconds"]; !ok {
		t.Fatalf("status missing uptime_seconds: %+v", statusData)
	}

	// 3. GET /api/players
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/api/players", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "testsecret"))
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("get players: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for players, got %d", resp.StatusCode)
	}

	// 4. POST /api/notice
	noticeBody, _ := json.Marshal(map[string]string{"message": "Hello from Admin E2E"})
	req, _ = http.NewRequest(http.MethodPost, baseURL+"/api/notice", bytes.NewReader(noticeBody))
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "testsecret"))
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("post notice: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for notice, got %d", resp.StatusCode)
	}

	// 5. GET /api/anticheat/alerts
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/api/anticheat/alerts", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "testsecret"))
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("get anticheat alerts: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for alerts, got %d", resp.StatusCode)
	}

	// 6. GET / static UI
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "testsecret"))
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("get root UI: %v", err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for UI, got %d", resp.StatusCode)
	}
	if !strings.Contains(buf.String(), "MMO Operations Dashboard") {
		t.Fatalf("root UI did not contain dashboard title: %s", buf.String())
	}
}

func TestBackupAndRestoreScripts(t *testing.T) {
	tempBackupDir := t.TempDir()
	rootDir := filepath.Join(serverRoot(t), "..")

	// 1. Run backup.sh
	backupCmd := exec.Command(filepath.Join(rootDir, "tools", "backup.sh"), tempBackupDir)
	backupCmd.Dir = rootDir
	backupCmd.Env = append(os.Environ(), "MMO_DB_URL="+dbURL(), "MMO_REDIS_ADDR="+redisAddr())
	out, err := backupCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("backup.sh failed: %v\nOutput: %s", err, string(out))
	}

	// Find the created backup tarball and sha256
	files, err := os.ReadDir(tempBackupDir)
	if err != nil {
		t.Fatalf("read backup dir: %v", err)
	}

	var tarballPath string
	var sha256Path string
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".tar.gz") {
			tarballPath = filepath.Join(tempBackupDir, f.Name())
		}
		if strings.HasSuffix(f.Name(), ".tar.gz.sha256") {
			sha256Path = filepath.Join(tempBackupDir, f.Name())
		}
	}

	if tarballPath == "" {
		t.Fatalf("no .tar.gz found in %s", tempBackupDir)
	}
	if sha256Path == "" {
		t.Fatalf("no .tar.gz.sha256 found in %s", tempBackupDir)
	}

	// 2. Run restore.sh with --yes
	restoreCmd := exec.Command(filepath.Join(rootDir, "tools", "restore.sh"), "--yes", tarballPath)
	restoreCmd.Dir = rootDir
	restoreCmd.Env = append(os.Environ(), "MMO_DB_URL="+dbURL(), "MMO_REDIS_ADDR="+redisAddr())
	out, err = restoreCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("restore.sh failed: %v\nOutput: %s", err, string(out))
	}
	t.Logf("restore output: %s", string(out))
}
