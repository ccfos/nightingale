package siteaccess

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func fixture(t *testing.T) (*Service, Snapshot, Actor) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+randomToken()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(
		&models.SiteAccessProjection{}, &models.SiteAccessUser{}, &models.SiteAccessAudit{}, &models.SiteAccessEvent{},
		&models.User{}, &models.Role{}, &models.RoleOperation{}, &models.UserGroup{}, &models.UserGroupMember{},
		&models.BusiGroup{}, &models.BusiGroupMember{}, &models.Target{}, &models.TargetBusiGroup{}, &models.AlertCurEvent{},
	); err != nil {
		t.Fatal(err)
	}
	for _, record := range []any{
		&models.BusiGroup{Id: 1, Name: "permitted"}, &models.BusiGroup{Id: 2, Name: "unapproved"},
		&models.AlertCurEvent{Id: 1, RuleName: "known", GroupId: 1, PromQl: "do not expose"},
		&models.AlertCurEvent{Id: 2, RuleName: "secret", GroupId: 2},
		&models.Target{Id: 1, Ident: "device1", Note: "prior", UpdateAt: 1},
		&models.Target{Id: 2, Ident: "device2", Note: "secret"},
		&models.Target{Id: 3, Ident: "unassigned"},
		&models.TargetBusiGroup{TargetIdent: "device1", GroupId: 1}, &models.TargetBusiGroup{TargetIdent: "device2", GroupId: 2},
	} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	cache := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = cache.Close() })
	service := &Service{
		cfg: Config{SiteID: "site-1", TenantID: "tenant-1", RemoteOrigin: "https://site.example.invalid", Issuer: "https://id.example.invalid", SiteName: "test"},
		db:  db, cache: cache, keys: map[string][]byte{"web": bytes.Repeat([]byte{1}, 32), "mobile": bytes.Repeat([]byte{2}, 32), "notify": bytes.Repeat([]byte{3}, 32)},
	}
	now := time.Now()
	person := Person{ID: "person-1", Issuer: service.cfg.Issuer, Subject: "stable-1", Name: "Engineer", Kind: "engineer", Active: true}
	grants := []Grant{
		{ID: "grant-1", PersonID: person.ID, Channel: "web", Version: 1, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), GroupIDs: []int64{1}, Active: true},
		{ID: "grant-2", PersonID: person.ID, Channel: "mobile", Version: 1, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), GroupIDs: []int64{1}, Active: true},
		{ID: "grant-3", PersonID: person.ID, Channel: "notify", Version: 1, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), GroupIDs: []int64{1}, Active: true},
	}
	snapshot := Snapshot{SiteID: service.cfg.SiteID, TenantID: service.cfg.TenantID, Version: 1, People: []Person{person}, Grants: grants}
	ack, err := service.apply(context.Background(), snapshot, now)
	if err != nil || strings.Join(ack.ReadyGrantIDs, ",") != "grant-1,grant-2,grant-3" {
		t.Fatalf("apply: %v %+v", err, ack)
	}
	actor := Actor{Issuer: person.Issuer, Subject: person.Subject, SiteID: snapshot.SiteID, TenantID: snapshot.TenantID,
		PersonID: person.ID, GrantID: grants[0].ID, Version: 1, Channel: "web", RequestID: "trace-1"}
	return service, snapshot, actor
}

func TestSyncRetainsSiteRoleChanges(t *testing.T) {
	s, snapshot, _ := fixture(t)
	if err := s.db.Where("role_name = ? AND operation = ?", managedRole, opNote).Delete(&models.RoleOperation{}).Error; err != nil {
		t.Fatal(err)
	}
	snapshot.Version++
	ack, err := s.apply(context.Background(), snapshot, time.Now())
	if err != nil || !strings.Contains(strings.Join(ack.ReadyGrantIDs, ","), "grant-1") {
		t.Fatalf("site Web authorization lost after a menu permission change: %+v %v", ack, err)
	}
	var count int64
	if err := s.db.Model(&models.RoleOperation{}).Where("role_name = ? AND operation = ?", managedRole, opNote).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("sync restored a site administrator's removed permission: count=%d error=%v", count, err)
	}
}

func newRequest(t *testing.T, s *Service, a Actor, method, path, body, session string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
	r.Header.Set("Origin", s.cfg.RemoteOrigin)
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	nonce := randomToken()
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	text := strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, digest(body), encoded, timestamp, nonce}, "\n")
	signer := hmac.New(sha256.New, s.keys[a.Channel])
	_, _ = signer.Write([]byte(text))
	r.Header.Set(actorHeader, encoded)
	r.Header.Set(timeHeader, timestamp)
	r.Header.Set(nonceHeader, nonce)
	r.Header.Set(signatureHeader, base64.RawURLEncoding.EncodeToString(signer.Sum(nil)))
	if session != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
	}
	return r
}

func serve(t *testing.T, r *gin.Engine, req *http.Request, status int) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: HTTP %d, wanted %d: %s", req.Method, req.URL, rec.Code, status, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func TestRemoteSiteScopeAndPreciseRevocation(t *testing.T) {
	s, snapshot, actor := fixture(t)
	r := gin.New()
	assets := http.FS(fstest.MapFS{
		"index.html":                     {Data: []byte(`<html><head><script type="module" src="/assets/site-access-abcd1234.js"></script></head><body><div id="root"></div></body></html>`)},
		"assets/site-access-abcd1234.js": {Data: []byte("export {}")},
	})
	s.Register(r, assets)
	token := randomToken()
	if err := s.cache.Set(context.Background(), sessionKey(s.cfg.SiteID, token), actorBinding(actor), time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	// The same signed request without the mTLS identity is rejected.
	req := newRequest(t, s, actor, "GET", prefix+"/api/alerts", "", "")
	req.TLS = nil
	serve(t, r, req, http.StatusForbidden)
	serve(t, r, newRequest(t, s, actor, "GET", prefix+"/api/alerts", "", ""), http.StatusUnauthorized)
	serve(t, r, newRequest(t, s, actor, "GET", prefix+"/", "", token), http.StatusSeeOther)
	pageHTML := string(serve(t, r, newRequest(t, s, actor, "GET", "/landing", "", token), http.StatusOK))
	if !strings.Contains(pageHTML, `id="root"`) || !strings.Contains(pageHTML, `name="nightingale-managed-session"`) {
		t.Fatal("managed SSO did not serve the native UI entry")
	}
	s.BindNative(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		identity, ok := ManagedIdentity(req.Context())
		if !ok || identity.UserID == 0 || len(identity.Groups) != 1 || identity.Groups[0] != 1 {
			t.Error("native router did not receive bound web identity")
		}
		w.WriteHeader(http.StatusOK)
	}))
	serve(t, r, newRequest(t, s, actor, "GET", "/api/n9e/self/profile", "", token), http.StatusOK)
	serve(t, r, newRequest(t, s, actor, "GET", "/api/n9e/users", "", token), http.StatusNotFound)
	assetPath := "/assets/site-access-abcd1234.js"
	serve(t, r, newRequest(t, s, actor, "GET", assetPath, "", ""), http.StatusUnauthorized)
	serve(t, r, newRequest(t, s, actor, "GET", assetPath, "", token), http.StatusOK)
	serve(t, r, newRequest(t, s, actor, "GET", "/assets/site-access-abcd1234.js.map", "", token), http.StatusNotFound)

	req = newRequest(t, s, actor, "GET", prefix+"/api/alerts?limit=1", "", token)
	replay := req.Clone(req.Context())
	page := string(serve(t, r, req, http.StatusOK))
	if !strings.Contains(page, `"total":1`) || strings.Contains(page, "secret") || strings.Contains(page, "promQl") {
		t.Fatalf("filter or projection changed: %s", page)
	}
	serve(t, r, replay, http.StatusForbidden)
	serve(t, r, newRequest(t, s, actor, "GET", prefix+"/api/alerts/2", "", token), http.StatusNotFound)
	serve(t, r, newRequest(t, s, actor, "GET", prefix+"/api/targets/3", "", token), http.StatusNotFound)
	body := serve(t, r, newRequest(t, s, actor, "GET", prefix+"/api/targets/1", "", token), http.StatusOK)
	var row targetSummary
	if err := json.Unmarshal(body, &row); err != nil {
		t.Fatal(err)
	}
	note := "authorized"
	writeBody, _ := json.Marshal(noteRequest{Note: &note, Version: row.Version})
	serve(t, r, newRequest(t, s, actor, "PUT", prefix+"/api/targets/1/note", string(writeBody), token), http.StatusOK)
	serve(t, r, newRequest(t, s, actor, "PUT", prefix+"/api/targets/1/note", string(writeBody), token), http.StatusConflict)
	serve(t, r, newRequest(t, s, actor, "PUT", prefix+"/api/targets/2/note", string(writeBody), token), http.StatusNotFound)
	var audit []models.SiteAccessAudit
	if err := s.db.Find(&audit).Error; err != nil || len(audit) != 1 || audit[0].RequestID != "trace-1" {
		t.Fatalf("note audit: %+v %v", audit, err)
	}

	snapshot.Version++
	snapshot.Grants[0].Active = false
	ack, err := s.apply(context.Background(), snapshot, time.Now())
	if err != nil || strings.Join(ack.ReadyGrantIDs, ",") != "grant-2,grant-3" {
		t.Fatalf("unrelated channels lost readiness: %v %+v", err, ack.ReadyGrantIDs)
	}
	serve(t, r, newRequest(t, s, actor, "GET", prefix+"/api/alerts", "", token), http.StatusForbidden)
	serve(t, r, newRequest(t, s, actor, "GET", assetPath, "", token), http.StatusForbidden)
	mobile := actor
	mobile.Channel, mobile.GrantID = "mobile", "grant-2"
	serve(t, r, newRequest(t, s, mobile, "GET", prefix+"/machine/mobile/targets/1", "", ""), http.StatusOK)

	// A healthy site uses the applied authorization snapshot, not forwarded headers.
	healthReq := httptest.NewRequest("GET", prefix+"/health", nil)
	serve(t, r, healthReq, http.StatusForbidden)
	healthReq.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
	serve(t, r, healthReq, http.StatusNoContent)
	if err := s.db.Model(&models.SiteAccessProjection{}).Where("site_id = ?", s.cfg.SiteID).
		Update("confirmed_at", time.Now().Add(-time.Minute).Unix()).Error; err != nil {
		t.Fatal(err)
	}
	serve(t, r, healthReq, http.StatusServiceUnavailable)
}

func TestMachineChannelAndEmployeeMapping(t *testing.T) {
	s, snapshot, web := fixture(t)
	employee := Person{ID: "employee-1", Issuer: s.cfg.Issuer, Subject: "employee-sub", Name: "New employee", Kind: "employee", Active: true}
	old := models.User{Username: "legacy", Nickname: "Old employee", Roles: managedRole, Password: "old-hash"}
	if err := s.db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	legacy := Person{ID: "employee-2", Issuer: s.cfg.Issuer, Subject: "legacy-sub", Name: "Old employee", Kind: "employee", Active: true, LocalUsername: old.Username}
	snapshot.Version++
	snapshot.People = append(snapshot.People, employee, legacy)
	if _, err := s.apply(context.Background(), snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	user, _, err := s.LocalEmployee(context.Background(), employee.Issuer, employee.Subject)
	if err != nil || user.Id == 0 || user.Roles != "" {
		t.Fatalf("local employee did not start unprivileged: %v", err)
	}
	bound, _, err := s.LocalEmployee(context.Background(), legacy.Issuer, legacy.Subject)
	if err != nil || bound.Id != old.Id || bound.Roles != old.Roles {
		t.Fatalf("old permissions not preserved: %v", err)
	}
	allowed, readOnly := s.LANAccess(context.Background(), user.Id, true, 0, false)
	if UnmanagedLocal(context.Background(), s.db, user.Id, nil) || !allowed || readOnly {
		t.Fatal("employee alternate authentication was not blocked")
	}
	r := gin.New()
	s.Register(r, nil)
	mobile := web
	mobile.Channel = "mobile"
	mobile.GrantID = "grant-2"
	body := string(serve(t, r, newRequest(t, s, mobile, "GET", prefix+"/machine/mobile/targets/1", "", ""), http.StatusOK))
	if strings.Contains(body, "note") || strings.Contains(body, "prior") {
		t.Fatalf("mobile note leaked: %s", body)
	}
	serve(t, r, newRequest(t, s, web, "GET", prefix+"/machine/mobile/targets/1", "", ""), http.StatusForbidden)

	notify := web
	notify.Channel = "notify"
	notify.GrantID = "grant-3"
	eligible := string(serve(t, r, newRequest(t, s, notify, "POST", prefix+"/machine/notify/eligibility", `{"alertId":1}`, ""), http.StatusOK))
	if !strings.Contains(eligible, `"eligible":true`) {
		t.Fatal(eligible)
	}
	ineligible := string(serve(t, r, newRequest(t, s, notify, "POST", prefix+"/machine/notify/eligibility", `{"alertId":2}`, ""), http.StatusOK))
	if !strings.Contains(ineligible, `"eligible":false`) || strings.Contains(ineligible, "secret") {
		t.Fatal(ineligible)
	}

	snapshot.Version++
	snapshot.People[1].Active = false
	if _, err := s.apply(context.Background(), snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := s.LANAccess(context.Background(), user.Id, true, 0, false); allowed {
		t.Fatal("removed employee can use an existing LAN session")
	}
}

func TestEmployeePasswordResetRejectsOldSessionAfterResync(t *testing.T) {
	ctx := context.Background()
	s, snapshot, _ := fixture(t)
	employee := Person{ID: "employee-reset", Issuer: s.cfg.Issuer, Subject: "employee-reset-sub", Name: "Employee", Kind: "employee", Active: true}
	snapshot.People = append(snapshot.People, employee)
	snapshot.Version++
	if _, err := s.apply(ctx, snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	user, previousVersion, err := s.LocalEmployee(ctx, employee.Issuer, employee.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if allowed, _ := s.LANAccess(ctx, user.Id, true, previousVersion, false); !allowed {
		t.Fatal("first session was denied")
	}

	snapshot.Version++
	snapshot.People[1].SessionVersion = previousVersion + 1
	if _, err := s.apply(ctx, snapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := s.LANAccess(ctx, user.Id, true, previousVersion, false); allowed {
		t.Fatal("session issued before password reset is still accepted")
	}
	relogin, currentVersion, err := s.LocalEmployee(ctx, employee.Issuer, employee.Subject)
	if err != nil || relogin.Id != user.Id || currentVersion != previousVersion+1 {
		t.Fatalf("fresh login did not retain the local identity and get the new session version: %v", err)
	}
	if allowed, _ := s.LANAccess(ctx, user.Id, true, currentVersion, false); !allowed {
		t.Fatal("session obtained after password reset was denied")
	}
}

func TestIncompleteWebPresetKeepsIndependentChannelsReady(t *testing.T) {
	s, snapshot, _ := fixture(t)
	snapshot.Version++
	snapshot.Grants[0].GroupIDs = []int64{1, 99}
	ack, err := s.apply(context.Background(), snapshot, time.Now())
	if err != nil || strings.Join(ack.ReadyGrantIDs, ",") != "grant-2,grant-3" {
		t.Fatalf("a missing group partially opened the web preset: %+v %v", ack, err)
	}
}

func TestLANReadOnlyGraceUsesOnlyActiveOnlineSessions(t *testing.T) {
	s, snapshot, _ := fixture(t)
	ctx := context.Background()
	now := time.Now()
	employee := Person{ID: "customer-user", Issuer: s.cfg.Issuer, Subject: "customer-sub", Name: "Customer", Kind: "employee", Active: true}
	snapshot.People = append(snapshot.People, employee)
	snapshot.Version++
	if _, err := s.apply(ctx, snapshot, now); err != nil {
		t.Fatal(err)
	}
	user, _, err := s.LocalEmployee(ctx, employee.Issuer, employee.Subject)
	if err != nil {
		t.Fatal(err)
	}
	check := func(managed, safe, wantAllowed, wantReadOnly bool) {
		t.Helper()
		allowed, readOnly := s.LANAccess(ctx, user.Id, managed, 0, safe)
		if allowed != wantAllowed || readOnly != wantReadOnly {
			t.Fatalf("managed=%t safe=%t got (%t,%t), want (%t,%t)", managed, safe, allowed, readOnly, wantAllowed, wantReadOnly)
		}
	}
	backdate := func(age time.Duration) {
		t.Helper()
		if err := s.db.Model(&models.SiteAccessProjection{}).Where("site_id = ?", s.cfg.SiteID).
			Update("confirmed_at", now.Add(-age).Unix()).Error; err != nil {
			t.Fatal(err)
		}
	}
	check(true, false, true, false)
	check(false, true, false, false)
	backdate(time.Minute)
	check(true, true, false, false)
	s.cfg.AllowLANReadonlyGrace = true
	check(true, true, true, true)
	check(true, false, false, false)
	check(false, true, false, false)
	if _, _, err := s.LocalEmployee(ctx, employee.Issuer, employee.Subject); err == nil {
		t.Fatal("a stale projection opened a new managed session")
	}
	backdate(31 * time.Minute)
	check(true, true, false, false)

	snapshot.Version++
	snapshot.People[1].Active = false
	if _, err := s.apply(ctx, snapshot, now); err != nil {
		t.Fatal(err)
	}
	backdate(time.Minute)
	check(true, true, false, false)
}

func TestInvalidLegacyMappingsLeaveOtherRosterAndNativeEmergencyHealthy(t *testing.T) {
	s, snapshot, _ := fixture(t)
	ctx := context.Background()
	s.cfg.LANEmergencyUsers = []string{"sealed-vault"}
	var users []models.User
	for _, user := range []models.User{
		{Username: "facility-chief", Roles: models.AdminRole}, {Username: "root"}, {Username: "sealed-vault"},
		{Username: "person-with-native-roles", Roles: managedRole},
	} {
		if err := s.db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		users = append(users, user)
	}
	for i, name := range []string{users[0].Username, users[1].Username, users[2].Username, users[3].Username, users[3].Username, "missing"} {
		tag := strconv.Itoa(i)
		snapshot.People = append(snapshot.People, Person{ID: "employee-" + tag, Issuer: s.cfg.Issuer, Subject: "sub-" + tag,
			Kind: "employee", Active: true, LocalUsername: name})
	}
	// Deliberately preserve an invalid pre-upgrade mapping to verify recovery.
	for _, i := range []int{0, 3} {
		tag := strconv.Itoa(i)
		if err := s.db.Create(&models.SiteAccessUser{PersonID: "employee-" + tag, Issuer: s.cfg.Issuer, Subject: "sub-" + tag, LocalID: users[i].Id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	snapshot.Version++
	ack, err := s.apply(ctx, snapshot, time.Now())
	if err != nil || strings.Join(ack.ReadyGrantIDs, ",") != "grant-1,grant-2,grant-3" ||
		strings.Join(ack.FailedPersonIDs, ",") != "employee-0,employee-1,employee-2,employee-4,employee-5" {
		t.Fatalf("valid engineer grants or mapping status failed to synchronize: %+v %v", ack, err)
	}
	for i, user := range users[:3] {
		if !UnmanagedLocal(ctx, s.db, user.Id, s.cfg.LANEmergencyUsers) {
			t.Fatalf("emergency account %d lost local authentication", i)
		}
		if allowed, _ := s.LANAccess(ctx, user.Id, true, 0, true); allowed {
			t.Fatalf("emergency account %d accepted managed session", i)
		}
	}
	for _, i := range []int{0, 1, 2, 4, 5} {
		if _, _, err := s.LocalEmployee(ctx, s.cfg.Issuer, "sub-"+strconv.Itoa(i)); err == nil {
			t.Fatalf("unavailable local mapping %d was accepted", i)
		}
	}
	person, _, err := s.LocalEmployee(ctx, s.cfg.Issuer, "sub-3")
	if err != nil || person.Id != users[3].Id {
		t.Fatalf("valid existing local employee mapping was not preserved: %v", err)
	}
}

func TestNativeAlertQueueFiltersCandidatesAndKeepsRetry(t *testing.T) {
	s, _, actor := fixture(t)
	s.cfg.AlertPush = true
	var link models.SiteAccessUser
	if err := s.db.First(&link, "person_id = ?", actor.PersonID).Error; err != nil {
		t.Fatal(err)
	}

	received := make(chan alertCandidates, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/site-control/agent/events" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var candidate alertCandidates
		if err := json.NewDecoder(r.Body).Decode(&candidate); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		failed := len(received) == 0
		received <- candidate
		if failed {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	s.cfg.ControlOrigin, s.client = server.URL, server.Client()
	ids := []int64{link.LocalID, 9999}
	for range 2 {
		if err := s.QueueAlert(context.Background(), 1, 100, ids); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	if err := s.flushEvents(context.Background(), now); err == nil {
		t.Fatal("failed transfer reported as successful")
	}
	if err := s.flushEvents(context.Background(), now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		dto := <-received
		if len(dto.People) != 1 || dto.People[0] != actor.PersonID || dto.AlertID != 1 || dto.RuleID != 100 {
			t.Fatalf("unexpected alert metadata: %+v", dto)
		}
	}
	var queued int64
	if err := s.db.Model(&models.SiteAccessEvent{}).Count(&queued).Error; err != nil || queued != 0 {
		t.Fatalf("event was not removed after acknowledgment: %v %d", err, queued)
	}
}
