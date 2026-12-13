// Package siteaccess owns the isolated control-plane-managed Nightingale ingress.
package siteaccess

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ccfos/nightingale/v6/center/cconf"
	"github.com/ccfos/nightingale/v6/models"
	nctx "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/oidcx"
	"github.com/ccfos/nightingale/v6/storage"
	"github.com/toolkits/pkg/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	prefix            = "/site/v17"
	managedRole       = "v17-maintainer"
	managedOwner      = "v17-control"
	staleWindow       = 45 * time.Second
	lanReadonlyWindow = 30 * time.Minute
	opAlerts          = "/alert-cur-events"
	opTargets         = "/targets"
	opNote            = "/targets/put"
)

var (
	errForbidden       = errors.New("site access denied")
	errProtectedLocal  = errors.New("local emergency accounts cannot be linked")
	errIdentityMapping = errors.New("site identity mapping is unavailable or conflicting")
)

type Config = cconf.SiteAccessConfig

type Person struct {
	ID             string `json:"id"`
	Issuer         string `json:"issuer"`
	Subject        string `json:"subject"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Active         bool   `json:"active"`
	LocalUsername  string `json:"localUsername,omitempty"`
	SessionVersion uint64 `json:"sessionVersion,omitempty"`
}

type Grant struct {
	ID       string    `json:"id"`
	PersonID string    `json:"personId"`
	Channel  string    `json:"channel"`
	Version  uint64    `json:"version"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	GroupIDs []int64   `json:"groupIds"`
	Active   bool      `json:"active"`
}

type Snapshot struct {
	SiteID     string   `json:"siteId"`
	TenantID   string   `json:"tenantId"`
	TenantName string   `json:"tenantName"`
	Version    uint64   `json:"version"`
	People     []Person `json:"people"`
	Grants     []Grant  `json:"grants"`
}

type acknowledgment struct {
	Version                   uint64   `json:"version"`
	GroupIDs                  []int64  `json:"groupIds"`
	Healthy                   bool     `json:"healthy"`
	ReadyGrantIDs             []string `json:"readyGrantIds"`
	FailedPersonIDs           []string `json:"failedPersonIds"`
	EmployeeSessionRevocation bool     `json:"employeeSessionRevocation"`
}

type Service struct {
	native atomic.Pointer[http.Handler]
	cfg    Config
	db     *gorm.DB
	cache  storage.Redis
	client *http.Client
	oidc   *oidcx.SsoClient
	keys   map[string][]byte
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.Path == "" && u.RawQuery == "" && u.Fragment == ""
}

func readKey(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(content)))
	if err != nil || len(key) < 32 {
		return nil, errors.New("site access signing key must be base64url and at least 32 bytes")
	}
	return key, nil
}

func New(cfg Config, db *gorm.DB, cache storage.Redis) (*Service, error) {
	if cfg.SiteName == "" {
		cfg.SiteName = cfg.SiteID
	}
	if db == nil || cache == nil || cfg.SiteID == "" || cfg.TenantID == "" ||
		!validOrigin(cfg.ControlOrigin) || !validOrigin(cfg.RemoteOrigin) || cfg.ClientID == "" {
		return nil, errors.New("incomplete site access configuration")
	}
	issuer, err := url.Parse(cfg.Issuer)
	if err != nil || issuer.Scheme != "https" || issuer.Hostname() == "" || issuer.User != nil ||
		issuer.RawQuery != "" || issuer.Fragment != "" {
		return nil, errors.New("site access requires a configured HTTPS issuer")
	}
	cert, err := tls.LoadX509KeyPair(cfg.ClientCertFile, cfg.ClientKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load site certificate: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("load site trust roots: %w", err)
	}
	if cfg.ControlCAFile != "" {
		pem, err := os.ReadFile(cfg.ControlCAFile)
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("load site control trust roots")
		}
	}
	secret, err := os.ReadFile(cfg.OIDCSecretFile)
	if err != nil || len(strings.TrimSpace(string(secret))) == 0 {
		return nil, errors.New("load site OIDC secret")
	}
	keys := make(map[string][]byte, 3)
	for channel, file := range map[string]string{"web": cfg.GatewayKeyFile, "mobile": cfg.MobileKeyFile, "notify": cfg.NotifyKeyFile} {
		key, err := readKey(file)
		if err != nil || (channel == "web" && len(key) == 0) {
			return nil, fmt.Errorf("invalid site %s signing key", channel)
		}
		for _, previous := range keys {
			if len(key) != 0 && slices.Equal(key, previous) {
				return nil, errors.New("site signing keys must be distinct for each channel")
			}
		}
		keys[channel] = key
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
	}
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	identity, err := oidcx.New(oidcx.Config{
		Enable:       true,
		SsoAddr:      cfg.Issuer,
		ClientId:     cfg.ClientID,
		ClientSecret: strings.TrimSpace(string(secret)),
		RedirectURL:  cfg.RemoteOrigin + prefix + "/callback",
		Scopes:       []string{"openid"},
	})
	if err != nil {
		return nil, fmt.Errorf("initialize site OIDC: %w", err)
	}
	return &Service{cfg: cfg, db: db, cache: cache, client: client, oidc: identity, keys: keys}, nil
}

func (s *Service) Start(ctx context.Context) {
	if s.cfg.AlertPush {
		go s.loopEvents(ctx)
	}
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			if err := s.sync(ctx); err != nil && ctx.Err() == nil {
				logger.Warningf("site access synchronization failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Service) sync(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.ControlOrigin+"/api/site-control/agent/snapshot", nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("site snapshot HTTP %d", resp.StatusCode)
	}
	var snapshot Snapshot
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 8<<20)).Decode(&snapshot); err != nil {
		return errors.New("invalid site snapshot JSON")
	}
	ack, err := s.apply(ctx, snapshot, time.Now())
	if err != nil {
		return err
	}
	return s.post(ctx, "/api/site-control/agent/ack", ack)
}

func (s *Service) post(ctx context.Context, path string, body any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.ControlOrigin+path, strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("site POST %s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}

func (s *Service) apply(ctx context.Context, snapshot Snapshot, now time.Time) (acknowledgment, error) {
	if snapshot.SiteID != s.cfg.SiteID || snapshot.TenantID != s.cfg.TenantID {
		return acknowledgment{}, errors.New("site snapshot identity mismatch")
	}
	ack := acknowledgment{Version: snapshot.Version, Healthy: true, EmployeeSessionRevocation: true, GroupIDs: []int64{}, ReadyGrantIDs: []string{}, FailedPersonIDs: []string{}}
	snapshot.People = slices.Clone(snapshot.People)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var prior models.SiteAccessProjection
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&prior, "site_id = ?", snapshot.SiteID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if prior.Version > snapshot.Version {
			return errors.New("refusing older site authorization snapshot")
		}
		if err := tx.Model(&models.BusiGroup{}).Where("id > 0").Order("id").Pluck("id", &ack.GroupIDs).Error; err != nil {
			return err
		}
		groups := make(map[int64]struct{}, len(ack.GroupIDs))
		for _, id := range ack.GroupIDs {
			groups[id] = struct{}{}
		}
		identities := make(map[string]int)
		legacyNames := make(map[string]int)
		people := make(map[string]bool)
		for _, person := range snapshot.People {
			if people[person.ID] {
				return errors.New("duplicate person in site snapshot")
			}
			people[person.ID] = true
			if person.Active {
				identities[person.Issuer+"\x00"+person.Subject]++
				if person.Kind == "employee" && person.LocalUsername != "" {
					legacyNames[strings.ToLower(person.LocalUsername)]++
				}
			}
		}
		activeGrants := make(map[string]map[string]Grant)
		for _, grant := range snapshot.Grants {
			if !grant.Active || !now.Before(grant.EndsAt) {
				continue
			}
			if !people[grant.PersonID] || grant.ID == "" || grant.Version == 0 ||
				(grant.Channel != "web" && grant.Channel != "mobile" && grant.Channel != "notify") {
				return errors.New("invalid active grant in site snapshot")
			}
			if activeGrants[grant.PersonID] == nil {
				activeGrants[grant.PersonID] = make(map[string]Grant)
			}
			if _, exists := activeGrants[grant.PersonID][grant.Channel]; exists {
				return errors.New("duplicate live channel grant in site snapshot")
			}
			activeGrants[grant.PersonID][grant.Channel] = grant
		}
		if len(activeGrants) > 0 {
			if err := ensureRole(tx); err != nil {
				return err
			}
		}
		reconciled := make(map[int64]bool)
		rejectMapping := func(index int, personID string) {
			snapshot.People[index].Active = false
			ack.FailedPersonIDs = append(ack.FailedPersonIDs, personID)
		}
		for index, person := range snapshot.People {
			if person.ID == "" || person.Issuer != s.cfg.Issuer || person.Subject == "" ||
				(person.Kind != "engineer" && person.Kind != "employee") {
				return errors.New("invalid person in site snapshot")
			}
			if !person.Active {
				continue
			}
			if identities[person.Issuer+"\x00"+person.Subject] > 1 {
				rejectMapping(index, person.ID)
				continue
			}
			if person.Kind == "employee" && legacyNames[strings.ToLower(person.LocalUsername)] > 1 {
				var known int64
				if err := tx.Model(&models.SiteAccessUser{}).Where("person_id = ?", person.ID).Count(&known).Error; err != nil {
					return err
				}
				if known == 0 {
					rejectMapping(index, person.ID)
					continue
				}
			}
			grants := activeGrants[person.ID]
			if person.Kind == "engineer" && len(grants) == 0 {
				continue
			}
			var link models.SiteAccessUser
			if person.Kind == "employee" && person.LocalUsername == "" {
				// A new customer is not materialized by polling. Once the
				// confirmed LAN login created it, poll can acknowledge its grants.
				err := tx.First(&link, "person_id = ?", person.ID).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				if err != nil {
					return err
				}
			} else {
				var err error
				link, err = s.ensureUser(tx, person, now)
				if errors.Is(err, errProtectedLocal) || errors.Is(err, errIdentityMapping) {
					rejectMapping(index, person.ID)
					logger.Warningf("skip managed local mapping for person %q: %v", person.ID, err)
					continue
				}
				if err != nil {
					return err
				}
			}
			if link.Issuer != person.Issuer || link.Subject != person.Subject || (person.Kind == "engineer") != (link.GroupID > 0) {
				rejectMapping(index, person.ID)
				continue
			}
			if person.Kind == "engineer" {
				desired := make(map[int64]string)
				for channel, grant := range grants {
					for _, id := range grant.GroupIDs {
						if _, exists := groups[id]; !exists {
							continue
						}
						if channel == "web" {
							desired[id] = "rw"
						} else if desired[id] == "" {
							desired[id] = "ro"
						}
					}
				}
				if err := bindGroups(tx, link.GroupID, desired); err != nil {
					return err
				}
				reconciled[link.GroupID] = true
			}
			user, err := models.UserGetById(nctx.NewContext(ctx, tx, true), link.LocalID)
			if err != nil {
				return err
			}
			if user == nil || user.IsAdmin() || (!link.Generated && protectedLocal(user, s.cfg.LANEmergencyUsers)) {
				rejectMapping(index, person.ID)
				continue
			}
			if user.IsDisabled() {
				continue
			}
			for _, grant := range grants {
				ready, err := grantReady(ctx, tx, user, grant, groups)
				if err != nil {
					return err
				}
				if ready {
					ack.ReadyGrantIDs = append(ack.ReadyGrantIDs, grant.ID)
				}
			}
		}

		// Only the group's centrally managed bindings are removed. Grants for
		// another channel can keep its authorized scope read-only.
		var managed []models.SiteAccessUser
		if err := tx.Where("group_id > 0").Find(&managed).Error; err != nil {
			return err
		}
		for _, link := range managed {
			if reconciled[link.GroupID] {
				continue
			}
			if err := bindGroups(tx, link.GroupID, nil); err != nil {
				return err
			}
		}
		slices.Sort(ack.ReadyGrantIDs)
		slices.Sort(ack.FailedPersonIDs)
		payload, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		state := models.SiteAccessProjection{SiteID: snapshot.SiteID, Version: snapshot.Version, Payload: models.SiteAccessPayload(payload), ConfirmedAt: now.Unix()}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&state).Error
	})
	return ack, err
}

func grantReady(ctx context.Context, tx *gorm.DB, user *models.User, grant Grant, known map[int64]struct{}) (bool, error) {
	auth := access{grant: grant, user: user}
	if grant.Channel == "web" {
		// The grant fixes which business groups may be maintained. Native local
		// roles independently determine the menus and operations for this user.
		local, err := models.MyBusiGroupIds(nctx.NewContext(ctx, tx, true), user.Id)
		if err != nil {
			return false, err
		}
		for _, id := range grant.GroupIDs {
			if _, exists := known[id]; !exists || !slices.Contains(local, id) {
				return false, nil
			}
		}
		if len(grant.GroupIDs) == 0 {
			return false, nil
		}
		return true, nil
	}
	operations := []string{opAlerts}
	if grant.Channel != "notify" {
		operations = append(operations, opTargets)
	}
	for _, operation := range operations {
		groups, err := auth.groups(ctx, tx, operation, false)
		if errors.Is(err, errForbidden) {
			continue
		}
		if err != nil {
			return false, err
		}
		for _, group := range groups {
			if _, found := known[group]; found {
				return true, nil
			}
		}
	}
	return false, nil
}

func ensureRole(tx *gorm.DB) error {
	var role models.Role
	err := tx.First(&role, "name = ?", managedRole).Error
	if err == nil {
		// Once provisioned, the site administrator owns the native role.
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	role = models.Role{Name: managedRole, Note: "V1.7 GVA-managed remote access"}
	if err := tx.Create(&role).Error; err != nil {
		return err
	}
	for _, op := range []string{opAlerts, opTargets, opNote} {
		entry := models.RoleOperation{RoleName: managedRole, Operation: op}
		if err := tx.Where(&entry).FirstOrCreate(&entry).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ensureUser(tx *gorm.DB, person Person, now time.Time) (models.SiteAccessUser, error) {
	var link models.SiteAccessUser
	err := tx.First(&link, "person_id = ?", person.ID).Error
	if err == nil {
		if link.Issuer != person.Issuer || link.Subject != person.Subject || (person.Kind == "engineer") != (link.GroupID > 0) {
			return link, errIdentityMapping
		}
		if !link.Generated {
			var user models.User
			if err := tx.First(&user, "id = ?", link.LocalID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return link, errIdentityMapping
				}
				return link, err
			}
			if person.LocalUsername != "" && user.Username != person.LocalUsername {
				return link, errIdentityMapping
			}
			if protectedLocal(&user, s.cfg.LANEmergencyUsers) {
				return link, errProtectedLocal
			}
		}
		return link, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return link, err
	}
	var bound int64
	if err := tx.Model(&models.SiteAccessUser{}).Where("issuer = ? AND subject = ?", person.Issuer, person.Subject).Count(&bound).Error; err != nil {
		return link, err
	}
	if bound > 0 {
		return link, errIdentityMapping
	}
	var user models.User
	if person.Kind == "employee" && person.LocalUsername != "" {
		if err := tx.First(&user, "username = ?", person.LocalUsername).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return link, errIdentityMapping
			}
			return link, err
		}
		if protectedLocal(&user, s.cfg.LANEmergencyUsers) {
			return link, errProtectedLocal
		}
		if err := tx.Model(&models.SiteAccessUser{}).Where("local_id = ?", user.Id).Count(&bound).Error; err != nil {
			return link, err
		}
		if bound > 0 {
			return link, errIdentityMapping
		}
	} else {
		local := digest(person.ID)[:24]
		if err := tx.Model(&models.User{}).Where("username = ?", "v17_"+local).Count(&bound).Error; err != nil {
			return link, err
		}
		if bound > 0 {
			return link, errIdentityMapping
		}
		user.FullSsoFields(managedOwner, "v17_"+local, person.Name, "", "", []string{})
		if person.Kind == "engineer" {
			user.Roles = managedRole
		}
		if err := tx.Create(&user).Error; err != nil {
			return link, err
		}
		link.Generated = true
	}
	link.PersonID, link.LocalID = person.ID, user.Id
	link.Issuer, link.Subject = person.Issuer, person.Subject
	if person.Kind == "engineer" {
		group := models.UserGroup{Name: "v17_" + digest(person.ID)[:24], Note: "V1.7 managed site access", CreateAt: now.Unix(), UpdateAt: now.Unix(), CreateBy: managedOwner, UpdateBy: managedOwner}
		if err := tx.Create(&group).Error; err != nil {
			return link, err
		}
		link.GroupID = group.Id
		if err := tx.Create(&models.UserGroupMember{GroupId: group.Id, UserId: user.Id}).Error; err != nil {
			return link, err
		}
	}
	return link, tx.Create(&link).Error
}

func bindGroups(tx *gorm.DB, team int64, desired map[int64]string) error {
	if team <= 0 {
		return errors.New("missing managed user group")
	}
	var current []models.BusiGroupMember
	if err := tx.Where("user_group_id = ?", team).Find(&current).Error; err != nil {
		return err
	}
	for _, binding := range current {
		if flag, exists := desired[binding.BusiGroupId]; exists && binding.PermFlag == flag {
			continue
		}
		if err := tx.Where("user_group_id = ? AND busi_group_id = ?", team, binding.BusiGroupId).Delete(&models.BusiGroupMember{}).Error; err != nil {
			return err
		}
	}
	for group, flag := range desired {
		member := models.BusiGroupMember{UserGroupId: team, BusiGroupId: group, PermFlag: flag}
		if err := tx.Where(&member).FirstOrCreate(&member).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) projection(db *gorm.DB, now time.Time, lock bool) (Snapshot, error) {
	return s.loadProjection(db, now, lock, staleWindow)
}

func (s *Service) loadProjection(db *gorm.DB, now time.Time, lock bool, validFor time.Duration) (Snapshot, error) {
	var row models.SiteAccessProjection
	if lock {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := db.First(&row, "site_id = ?", s.cfg.SiteID).Error; err != nil {
		return Snapshot{}, err
	}
	elapsed := now.Sub(time.Unix(row.ConfirmedAt, 0))
	if elapsed < -time.Second || elapsed >= validFor {
		return Snapshot{}, errors.New("site authorization synchronization is stale")
	}
	var snapshot Snapshot
	err := json.Unmarshal([]byte(row.Payload), &snapshot)
	return snapshot, err
}

// LocalEmployee checks membership for the managed LAN OIDC login and lazily
// creates a no-roles user when no approved legacy mapping already exists.
func (s *Service) LocalEmployee(ctx context.Context, issuer, subject string) (*models.User, uint64, error) {
	var user *models.User
	var sessionVersion uint64
	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		snapshot, err := s.projection(tx, now, true)
		if err != nil {
			return err
		}
		for _, person := range snapshot.People {
			if person.Issuer != issuer || person.Subject != subject || person.Kind != "employee" || !person.Active {
				continue
			}
			link, err := s.ensureUser(tx, person, now)
			if err != nil {
				return err
			}
			user, err = models.UserGetById(nctx.NewContext(ctx, tx, true), link.LocalID)
			if err != nil {
				return err
			}
			if user == nil || user.IsDisabled() || user.IsAdmin() || (!link.Generated && protectedLocal(user, s.cfg.LANEmergencyUsers)) {
				return errForbidden
			}
			sessionVersion = person.SessionVersion
			return nil
		}
		return errForbidden
	})
	return user, sessionVersion, err
}

func digest(input string) string {
	hash := sha256.Sum256([]byte(input))
	return hex.EncodeToString(hash[:])
}

func randomToken() string {
	return base64.RawURLEncoding.EncodeToString(randBytes())
}

func randBytes() []byte {
	var random [32]byte
	_, _ = rand.Read(random[:])
	return random[:]
}

// LANAccess distinguishes online access from the optional read-only grace.
func (s *Service) LANAccess(ctx context.Context, id int64, managedSession bool, sessionVersion uint64, safeRead bool) (allowed, readOnly bool) {
	db := s.db.WithContext(ctx)
	link, err := managedLocalLink(db, id, s.cfg.LANEmergencyUsers)
	if err != nil {
		return false, false
	}
	if link == nil {
		return !managedSession, false
	}
	if !managedSession || link.GroupID > 0 {
		return false, false
	}
	now := time.Now()
	snapshot, err := s.projection(db, now, false)
	readOnly = err != nil
	if readOnly && s.cfg.AllowLANReadonlyGrace && safeRead {
		snapshot, err = s.loadProjection(db, now, false, lanReadonlyWindow)
	}
	if err != nil {
		return false, false
	}
	for _, person := range snapshot.People {
		if person.ID == link.PersonID && person.Issuer == link.Issuer &&
			person.Subject == link.Subject && person.Kind == "employee" && person.Active && person.SessionVersion == sessionVersion {
			return true, readOnly
		}
	}
	return false, false
}

func protectedLocal(user *models.User, emergencyUsers []string) bool {
	if user.Id == 1 || strings.EqualFold(user.Username, "root") || strings.EqualFold(user.Username, "admin") ||
		slices.Contains(strings.Fields(user.Roles), models.AdminRole) {
		return true
	}
	for _, name := range emergencyUsers {
		if strings.EqualFold(user.Username, strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

func managedLocalLink(db *gorm.DB, id int64, emergencyUsers []string) (*models.SiteAccessUser, error) {
	var link models.SiteAccessUser
	err := db.First(&link, "local_id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A conflicting historical mapping must never disable native recovery.
	if link.GroupID == 0 {
		var user models.User
		if err := db.First(&user, "id = ?", id).Error; err != nil {
			return nil, err
		}
		if !link.Generated && protectedLocal(&user, emergencyUsers) {
			return nil, nil
		}
		if link.Generated && slices.Contains(strings.Fields(user.Roles), models.AdminRole) {
			return nil, errProtectedLocal
		}
	}
	return &link, nil
}

// UnmanagedLocal checks whether legacy authentication is allowed for the user.
func UnmanagedLocal(ctx context.Context, db *gorm.DB, id int64, emergencyUsers []string) bool {
	link, err := managedLocalLink(db.WithContext(ctx), id, emergencyUsers)
	return err == nil && link == nil
}
