package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupTestFire 准备基于内存 sqlite 的 Router 并预置一个业务组。
// 每次 setup 重置限流表，避免用例间互相影响。
func setupTestFire(t *testing.T) (*Router, *ctx.Context, int64) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.BusiGroup{}, &models.AlertMute{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	c := &ctx.Context{DB: db, IsCenter: true}
	rt := &Router{Ctx: c}

	bg := &models.BusiGroup{Name: "infra"}
	if err := db.Create(bg).Error; err != nil {
		t.Fatalf("seed busi group: %v", err)
	}

	testFireMu.Lock()
	testFireLastRun = map[string]time.Time{}
	testFireMu.Unlock()
	return rt, c, bg.Id
}

type testFireStageResp struct {
	Stage  string                 `json:"stage"`
	Status string                 `json:"status"`
	Data   map[string]interface{} `json:"data"`
}

type testFireResp struct {
	Dat struct {
		Event  map[string]interface{} `json:"event"`
		Stages []testFireStageResp    `json:"stages"`
	} `json:"dat"`
	Err string `json:"err"`
}

// callTestFire 直接调用 handler。ginx.Bomb 以 panic 形式中断（生产环境由中间件恢复），
// 这里捕获后以 panicked=true 返回。
func callTestFire(t *testing.T, rt *Router, bgid int64, form AlertRuleTestFireForm) (resp *testFireResp, panicked bool) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body, err := json.Marshal(form)
	if err != nil {
		t.Fatalf("marshal form: %v", err)
	}
	c.Request = httptest.NewRequest("POST", "/", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", bgid)}}
	c.Set("user", &models.User{Id: 1, Username: "tester"})
	c.Set("username", "tester")

	defer func() {
		if r := recover(); r != nil {
			panicked = true
		}
	}()
	rt.alertRuleTestFire(c)

	resp = &testFireResp{}
	if err := json.Unmarshal(w.Body.Bytes(), resp); err != nil {
		t.Fatalf("unmarshal resp: %v, body: %s", err, w.Body.String())
	}
	return resp, false
}

func stageByName(t *testing.T, resp *testFireResp, name string) testFireStageResp {
	t.Helper()
	for _, s := range resp.Dat.Stages {
		if s.Stage == name {
			return s
		}
	}
	t.Fatalf("stage %q not found in %v", name, resp.Dat.Stages)
	return testFireStageResp{}
}

// 基础链路：mock 样本 + 干跑，七段报告齐全，事件字段合成正确
func TestAlertRuleTestFire_Basic(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config: models.AlertRule{
			Name:          "cpu high",
			NotifyVersion: 1,
		},
	})
	if panicked {
		t.Fatal("handler panicked")
	}
	if resp.Err != "" {
		t.Fatalf("unexpected err: %s", resp.Err)
	}

	wantStages := []string{"query_check", "synthesize", "effective", "pipeline", "mute", "notify"}
	if len(resp.Dat.Stages) != len(wantStages) {
		t.Fatalf("stages count: got %d, want %d", len(resp.Dat.Stages), len(wantStages))
	}
	for i, name := range wantStages {
		if resp.Dat.Stages[i].Stage != name {
			t.Fatalf("stage[%d]: got %q, want %q", i, resp.Dat.Stages[i].Stage, name)
		}
	}

	if got := resp.Dat.Event["rule_name"]; got != "[TEST] cpu high" {
		t.Fatalf("rule_name: got %v, want [TEST] cpu high", got)
	}
	if got := resp.Dat.Event["severity"]; got != float64(2) {
		t.Fatalf("default severity: got %v, want 2", got)
	}
	if got := resp.Dat.Event["is_recovered"]; got != false {
		t.Fatalf("is_recovered: got %v, want false", got)
	}
	if got := resp.Dat.Event["group_name"]; got != "infra" {
		t.Fatalf("group_name: got %v, want infra", got)
	}
	// 事件详情页靠 rule_config 渲染告警条件，必须与真实事件一样携带
	if resp.Dat.Event["rule_config"] == nil {
		t.Fatal("event rule_config should carry the rule config for the detail page")
	}

	tags, _ := resp.Dat.Event["tags"].([]interface{})
	joined := fmt.Sprintf("%v", tags)
	if !strings.Contains(joined, "rulename=cpu high") {
		t.Fatalf("tags missing rulename: %v", tags)
	}

	if stageByName(t, resp, "synthesize").Data["sample_source"] != "mock" {
		t.Fatalf("sample_source: want mock")
	}
	if stageByName(t, resp, "effective").Status != "pass" {
		t.Fatalf("effective status: want pass, got %v", stageByName(t, resp, "effective"))
	}
	// NotifyVersion=1 且未配置通知规则：这是新人最常见的坑，应显式警示
	notify := stageByName(t, resp, "notify")
	if notify.Status != "warn" || notify.Data["no_targets"] != true {
		t.Fatalf("notify stage should warn no_targets, got %+v", notify)
	}
}

// 真实样本：labels 进事件标签、内部 label(__name__) 被剔除、trigger_value 取样本值
func TestAlertRuleTestFire_RealSample(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Severity: 1,
		Sample: &TestFireSample{
			Labels: map[string]string{"ident": "web-01", "__name__": "cpu_usage_active"},
			Value:  92.3,
			Query:  "cpu_usage_active > 80",
		},
		Config: models.AlertRule{Name: "cpu high", NotifyVersion: 1},
	})
	if panicked {
		t.Fatal("handler panicked")
	}

	if got := stageByName(t, resp, "synthesize").Data["sample_source"]; got != "real" {
		t.Fatalf("sample_source: got %v, want real", got)
	}
	if got := resp.Dat.Event["trigger_value"]; got != "92.3" {
		t.Fatalf("trigger_value: got %v, want 92.3", got)
	}
	if got := resp.Dat.Event["severity"]; got != float64(1) {
		t.Fatalf("severity: got %v, want 1", got)
	}
	tags := fmt.Sprintf("%v", resp.Dat.Event["tags"])
	if !strings.Contains(tags, "ident=web-01") {
		t.Fatalf("tags missing ident: %v", tags)
	}
	if strings.Contains(tags, "__name__") {
		t.Fatalf("tags should not contain internal labels: %v", tags)
	}
}

// annotations 中的 {{$value}} 模板变量应被渲染
func TestAlertRuleTestFire_AnnotationsRendered(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config: models.AlertRule{
			Name:            "cpu high",
			NotifyVersion:   1,
			AnnotationsJSON: map[string]string{"summary": "value is {{$value}}"},
		},
	})
	if panicked {
		t.Fatal("handler panicked")
	}

	annotations, _ := resp.Dat.Event["annotations"].(map[string]interface{})
	if got := annotations["summary"]; got != "value is 81.5" {
		t.Fatalf("annotations.summary: got %v, want 'value is 81.5'", got)
	}
	if stageByName(t, resp, "synthesize").Status != "pass" {
		t.Fatalf("synthesize should pass")
	}
}

// 规则被禁用：effective 段警示但链路继续走完
func TestAlertRuleTestFire_DisabledWarn(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config:   models.AlertRule{Name: "cpu high", Disabled: 1, NotifyVersion: 1},
	})
	if panicked {
		t.Fatal("handler panicked")
	}

	effective := stageByName(t, resp, "effective")
	if effective.Status != "warn" || effective.Data["disabled"] != true {
		t.Fatalf("effective should warn disabled, got %+v", effective)
	}
	if len(resp.Dat.Stages) != 6 {
		t.Fatalf("chain should continue after disabled warn, stages: %d", len(resp.Dat.Stages))
	}
}

// 规则开启「只在本业务组生效」：生效检查里的 BgNotMatchMuteStrategy 会解引用 TargetCache，
// 单测环境为空，必须走 nil 保护而不是 panic
func TestAlertRuleTestFire_EnableInBGWithoutTargetCache(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config:   models.AlertRule{Name: "cpu high", NotifyVersion: 1, EnableInBG: 1},
	})
	if panicked {
		t.Fatal("handler panicked, TargetCache nil guard missing")
	}

	effective := stageByName(t, resp, "effective")
	if effective.Data["bg_match"] != true {
		t.Fatalf("bg_match should fall back to true without TargetCache, got %+v", effective)
	}
}

// 规则开启「只在本业务组生效」且 TargetCache 可用：mock 样本的 ident 是虚构的，不做归属判定；
// 真实样本的 ident 查不到机器（如机器已删除）时与引擎一致判为不匹配
func TestAlertRuleTestFire_EnableInBGIdentNotFound(t *testing.T) {
	rt, _, bgid := setupTestFire(t)
	rt.TargetCache = &memsto.TargetCacheType{}
	rt.TargetCache.Set(map[string]*models.Target{}, 0, 0)

	cfg := models.AlertRule{Name: "cpu high", NotifyVersion: 1, EnableInBG: 1}

	resp, _ := callTestFire(t, rt, bgid, AlertRuleTestFireForm{SkipSend: true, Config: cfg})
	if effective := stageByName(t, resp, "effective"); effective.Data["bg_match"] != true {
		t.Fatalf("mock sample should skip busi group check, got %+v", effective)
	}

	testFireMu.Lock()
	testFireLastRun = map[string]time.Time{}
	testFireMu.Unlock()

	resp, _ = callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config:   cfg,
		Sample:   &TestFireSample{Labels: map[string]string{"ident": "deleted-host"}, Value: 91},
	})
	effective := stageByName(t, resp, "effective")
	if effective.Data["bg_match"] != false || effective.Status != testFireStageWarn {
		t.Fatalf("real sample with unknown ident should not match busi group, got %+v", effective)
	}
}

// 恢复类型事件：未开启「恢复时通知」时，与真实链路一致跳过发送并警示
func TestAlertRuleTestFire_RecoverEvent(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend:  true,
		EventType: "recover",
		Config:    models.AlertRule{Name: "cpu high", NotifyVersion: 1},
	})
	if panicked {
		t.Fatal("handler panicked")
	}
	if got := resp.Dat.Event["is_recovered"]; got != true {
		t.Fatalf("is_recovered: got %v, want true", got)
	}
	// 零值恢复时间会被前端渲染成 1970-01-01
	if sec, ok := resp.Dat.Event["recover_time"].(float64); !ok || sec <= 0 {
		t.Fatalf("recover_time should be set on recovered test event, got %v", resp.Dat.Event["recover_time"])
	}
	notify := stageByName(t, resp, "notify")
	if notify.Status != "warn" || notify.Data["recover_notify_disabled"] != true {
		t.Fatalf("notify stage should warn recover_notify_disabled, got %+v", notify)
	}
}

// 开启「恢复时通知」的恢复事件正常走通知段
func TestAlertRuleTestFire_RecoverEventNotifyEnabled(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend:  true,
		EventType: "recover",
		Config:    models.AlertRule{Name: "cpu high", NotifyVersion: 1, NotifyRecovered: 1},
	})
	if panicked {
		t.Fatal("handler panicked")
	}
	notify := stageByName(t, resp, "notify")
	if notify.Data["recover_notify_disabled"] == true {
		t.Fatalf("notify stage should not report recover_notify_disabled when enabled, got %+v", notify)
	}
}

// 去重助手：重复 id 保序去重，防止单请求内放大发送/执行
func TestDedupHelpers(t *testing.T) {
	if got := dedupInt64([]int64{7, 7, 8, 7, 9, 8}); len(got) != 3 || got[0] != 7 || got[1] != 8 || got[2] != 9 {
		t.Fatalf("dedupInt64: got %v, want [7 8 9]", got)
	}
	pcs := []models.PipelineConfig{
		{PipelineId: 1, Enable: true},
		{PipelineId: 1, Enable: true},
		{PipelineId: 2, Enable: false},
		{PipelineId: 0, Enable: true},
		{PipelineId: 0, Enable: true},
	}
	got := dedupPipelineConfigs(pcs)
	// pipeline 1 去重一次；pipeline 2 保留；id==0 的两项不构成放大，原样保留
	if len(got) != 4 || got[0].PipelineId != 1 || got[1].PipelineId != 2 || got[2].PipelineId != 0 || got[3].PipelineId != 0 {
		t.Fatalf("dedupPipelineConfigs: got %+v", got)
	}
}

// 单请求引用过多通知规则应被拒（放大防护）
func TestAlertRuleTestFire_TooManyNotifyRules(t *testing.T) {
	rt, _, bgid := setupTestFire(t)

	ids := make([]int64, 0, testFireMaxNotifyRules+1)
	for i := 0; i < testFireMaxNotifyRules+1; i++ {
		ids = append(ids, int64(i+1))
	}
	if _, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config:   models.AlertRule{Name: "r", NotifyVersion: 1, NotifyRuleIds: ids},
	}); !panicked {
		t.Fatal("too many notify rules should be rejected")
	}
}

// 流水线归属：group_id == 本规则业务组的流水线，非管理员也应放行（请求已过 bgrw）
func TestAlertRuleTestFire_PipelineSameBgAllowed(t *testing.T) {
	rt, c, bgid := setupTestFire(t)
	if err := c.DB.AutoMigrate(&models.EventPipeline{}); err != nil {
		t.Fatalf("migrate pipeline: %v", err)
	}
	p := &models.EventPipeline{Name: "p1", GroupId: bgid}
	if err := c.DB.Create(p).Error; err != nil {
		t.Fatalf("seed pipeline: %v", err)
	}

	resp, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true, // 干跑，不实际执行流水线节点
		Config: models.AlertRule{
			Name:            "r",
			NotifyVersion:   1,
			PipelineConfigs: []models.PipelineConfig{{PipelineId: p.ID, Enable: true}},
		},
	})
	if panicked {
		t.Fatal("pipeline in the rule's own business group should be allowed")
	}
	if stageByName(t, resp, "pipeline").Status == "" {
		t.Fatal("pipeline stage missing")
	}
}

// 流水线归属：group_id 属于其他业务组、非管理员无权限，应 403
func TestAlertRuleTestFire_PipelineOtherBgForbidden(t *testing.T) {
	rt, c, bgid := setupTestFire(t)
	if err := c.DB.AutoMigrate(&models.EventPipeline{}); err != nil {
		t.Fatalf("migrate pipeline: %v", err)
	}
	// GroupId 指向一个当前用户无权访问、且不存在的业务组
	p := &models.EventPipeline{Name: "other", GroupId: 777777}
	if err := c.DB.Create(p).Error; err != nil {
		t.Fatalf("seed pipeline: %v", err)
	}

	if _, panicked := callTestFire(t, rt, bgid, AlertRuleTestFireForm{
		SkipSend: true,
		Config: models.AlertRule{
			Name:            "r",
			NotifyVersion:   1,
			PipelineConfigs: []models.PipelineConfig{{PipelineId: p.ID, Enable: true}},
		},
	}); !panicked {
		t.Fatal("pipeline in another business group should be forbidden")
	}
}

// 脱敏：错误串里出现凭据字段名标记时整体隐藏，避免流水线节点凭据经 node_results 泄露
func TestRedactSensitive(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		// callback 处理器把整个 config 结构体格式化进 error 的真实形态
		{"failed to send request: dial timeout processor: &{HTTPConfig:{Url:http://x AuthPassword:s3cret Headers:map[Authorization:Bearer t]}}", "(details hidden for security)"},
		{"header contains token abc", "(details hidden for security)"},
		{"connection refused", "connection refused"},
		{"", ""},
	}
	for _, c := range cases {
		if got := redactSensitive(c.in); got != c.want {
			t.Fatalf("redactSensitive(%q): got %q, want %q", c.in, got, c.want)
		}
	}

	// 过长的普通错误被截断
	long := strings.Repeat("a", 500)
	got := redactSensitive(long)
	if len(got) != 303 || !strings.HasSuffix(got, "...") {
		t.Fatalf("long error should be truncated to 303 chars ending with ..., got len %d", len(got))
	}
}

// A repeated fire by the same user in the same busi group within the
// configured interval is rate limited.
func TestAlertRuleTestFire_RateLimit(t *testing.T) {
	rt, _, bgid := setupTestFire(t)
	rt.Center.TestFire.MinInterval = time.Minute

	form := AlertRuleTestFireForm{
		SkipSend: true,
		Config:   models.AlertRule{Name: "cpu high", NotifyVersion: 1},
	}
	if _, panicked := callTestFire(t, rt, bgid, form); panicked {
		t.Fatal("first call should succeed")
	}
	if _, panicked := callTestFire(t, rt, bgid, form); !panicked {
		t.Fatal("second call within the interval should be rate limited")
	}
}

func TestTestFireAllow(t *testing.T) {
	testFireMu.Lock()
	testFireLastRun = map[string]time.Time{}
	testFireMu.Unlock()

	const interval = time.Minute
	if !testFireAllow("1:1", interval) {
		t.Fatal("first fire should be allowed")
	}
	if testFireAllow("1:1", interval) {
		t.Fatal("second fire within the interval should be rejected")
	}
	if !testFireAllow("1:2", interval) {
		t.Fatal("another busi group should not share the limit")
	}

	// Pretend the last fire happened before the interval.
	testFireMu.Lock()
	testFireLastRun["1:1"] = time.Now().Add(-2 * interval)
	testFireMu.Unlock()
	if !testFireAllow("1:1", interval) {
		t.Fatal("fire after the interval should be allowed")
	}
}

func TestTestFireMinInterval(t *testing.T) {
	cases := []struct {
		configured time.Duration
		want       time.Duration
	}{
		{0, defaultTestFireMinInterval},
		{-time.Second, defaultTestFireMinInterval},
		{5 * time.Second, 5 * time.Second},
	}
	for _, tc := range cases {
		rt := &Router{}
		rt.Center.TestFire.MinInterval = tc.configured
		if got := rt.testFireMinInterval(); got != tc.want {
			t.Fatalf("configured %v: want %v, got %v", tc.configured, tc.want, got)
		}
	}
}

func TestRunTestFireNotifyPreparesBeforeRenderingAndFanout(t *testing.T) {
	rt, nctx, _ := setupTestFire(t)
	if err := nctx.DB.AutoMigrate(&models.NotifyChannelConfig{}, &models.MessageTemplate{}, &models.Configs{}); err != nil {
		t.Fatal(err)
	}
	type message struct {
		Content  string `json:"content"`
		ImageKey string `json:"image"`
	}
	messages := make(chan message, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body message
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode notification: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case messages <- body:
		default:
			t.Error("unexpected extra notification")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ch := &models.NotifyChannelConfig{Ident: "callback", RequestType: "http", Enable: true,
		ParamConfig: &models.NotifyParamConfig{UserInfo: &models.UserInfo{ContactKey: "email"}},
		RequestConfig: &models.RequestConfig{
			HTTPRequestConfig: &models.HTTPRequestConfig{URL: server.URL, Method: "POST", Timeout: 1000,
				Headers: map[string]string{"Content-Type": "application/json"},
				Request: models.RequestDetail{Body: `{"content":"{{$tpl.content}}","image":"{{$params.shot_image_key}}"}`}},
		},
	}
	tpl := &models.MessageTemplate{Content: map[string]string{"content": "{{ $event.RuleName }}:{{ $event.RuleConfigJson.snapshot_pic_url }}"}}
	if err := nctx.DB.Create(ch).Error; err != nil {
		t.Fatal(err)
	}
	if err := nctx.DB.Create(tpl).Error; err != nil {
		t.Fatal(err)
	}
	rt.UserCache = &memsto.UserCacheType{}
	rt.UserCache.Set(map[int64]*models.User{1: {Id: 1, Email: "first@example.test"}, 2: {Id: 2, Email: "second@example.test"}}, 2, 1, 0, 0)

	const ruleID = 7
	rules := map[int64]*models.NotifyRule{ruleID: {ID: ruleID, Enable: true, NotifyConfigs: []models.NotifyConfig{{
		ChannelID: ch.ID, TemplateID: tpl.ID, Severities: []int{1},
		Params: map[string]any{"user_ids": []int64{1, 2}},
	}}}}
	cfg := &models.AlertRule{NotifyVersion: 1, NotifyRuleIds: []int64{ruleID}}
	event := &models.AlertCurEvent{RuleName: "Test alert", Severity: 1, NotifyRuleIds: []int64{ruleID}}

	prepares := 0
	rt.TestFireNotifyPrepare = func(_ *ctx.Context, events []*models.AlertCurEvent, cfg *models.NotifyConfig,
		channel *models.NotifyChannelConfig, client *http.Client) ([]*models.AlertCurEvent, *models.NotifyConfig, error) {
		prepares++
		if client == nil || channel.ID != ch.ID {
			t.Fatalf("unexpected preparation context: channel=%d client=%v", channel.ID, client)
		}
		copyEvent := events[0].DeepCopy()
		copyEvent.RuleConfigJson = map[string]any{"snapshot_pic_url": "uploaded"}
		copyConfig := *cfg
		copyConfig.Params = maps.Clone(cfg.Params)
		copyConfig.Params["shot_image_key"] = "uploaded"
		return []*models.AlertCurEvent{copyEvent}, &copyConfig, nil
	}

	rt.runTestFireNotify(cfg, event, true, "tester", rules)
	if prepares != 0 || len(messages) != 0 {
		t.Fatal("dry-run prepared or sent a notification")
	}
	stage := rt.runTestFireNotify(cfg, event, false, "tester", rules)
	results, _ := stage.Data["results"].([]gin.H)
	if len(results) != 1 || results[0]["sent"] != true || prepares != 1 || len(messages) != 2 {
		t.Fatalf("results=%v preparations=%d deliveries=%d", results, prepares, len(messages))
	}
	for range 2 {
		if got := <-messages; got.Content != "Test alert:uploaded" || got.ImageKey != "uploaded" {
			t.Fatalf("unexpected delivery: %+v", got)
		}
	}
	if event.RuleConfigJson != nil || rules[ruleID].NotifyConfigs[0].Params["shot_image_key"] != nil {
		t.Fatal("preparation modified the original event or notify config")
	}
}
