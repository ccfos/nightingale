package models

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/ccfos/nightingale/v6/pkg/secu"

	"github.com/pkg/errors"
	"github.com/toolkits/pkg/logger"
	"github.com/toolkits/pkg/runner"
	"github.com/toolkits/pkg/str"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Configs struct { //ckey+external
	Id                 int64  `json:"id" gorm:"primaryKey"`
	Ckey               string `json:"ckey"` // Before inserting external configs, check if they are already defined as built-in configs.
	Cval               string `json:"cval"`
	Note               string `json:"note"`
	External           int    `json:"external"`  //Controls frontend list display: 0 hides built-in (default), 1 shows external
	Encrypted          int    `json:"encrypted"` //Indicates whether the value(cval) is encrypted (1 for ciphertext, 0 for plaintext(default))
	CreateAt           int64  `json:"create_at"`
	CreateBy           string `json:"create_by"`
	UpdateAt           int64  `json:"update_at"`
	UpdateBy           string `json:"update_by"`
	UpdateByNickname   string `json:"update_by_nickname" gorm:"-"`
	PasswordPolicySlot *int   `json:"-" gorm:"uniqueIndex:uniq_configs_password_policy"`
}

var signingKeyConfigNames = []string{JWT_SIGNING_KEY, "mcp_signing_key"}

func IsSigningKeyConfig(key string) bool {
	for _, reserved := range signingKeyConfigNames {
		if strings.EqualFold(strings.TrimSpace(key), reserved) {
			return true
		}
	}
	return false
}

func withoutSigningKeyConfigs(db *gorm.DB) *gorm.DB {
	return db.Where("LOWER(TRIM(COALESCE(ckey, ''))) NOT IN ?", signingKeyConfigNames)
}

func (Configs) TableName() string {
	return "configs"
}

func configExternalEq(value int) clause.Eq {
	return clause.Eq{
		Column: clause.Column{Name: "external"},
		Value:  value,
	}
}

func builtinConfigByKey(db *gorm.DB, key string) *gorm.DB {
	query := withoutSigningKeyConfigs(db).Where("ckey = ?", key).Where(configExternalEq(0))
	var exactKey string
	switch db.Dialector.Name() {
	case "mysql":
		exactKey = "BINARY ckey"
	case "sqlite":
		exactKey = "ckey COLLATE BINARY"
	case "postgres":
		exactKey = `ckey COLLATE "C"`
	default:
		return query
	}
	// Some config writers authorize reserved keys in Go. Database collations
	// must not let another spelling read or update the reserved policy row.
	if key == PasswordPolicyConfigKey {
		return query.Where(exactKey+" = ?", PasswordPolicyConfigKey)
	}
	return query.Where(exactKey+" <> ?", PasswordPolicyConfigKey)
}

var (
	ConfigExternal  = 1 //external type
	ConfigEncrypted = 1 //ciphertext
)

const (
	SALT                     = "salt"
	RSA_PRIVATE_KEY          = "rsa_private_key"
	RSA_PUBLIC_KEY           = "rsa_public_key"
	RSA_PASSWORD             = "rsa_password"
	JWT_SIGNING_KEY          = "jwt_signing_key"
	PHONE_ENCRYPTION_ENABLED = "phone_encryption_enabled" // 手机号加密开关
)

// 手机号加密配置缓存
var (
	phoneEncryptionCache struct {
		sync.RWMutex
		enabled    bool
		privateKey []byte
		publicKey  []byte
		password   string
		loaded     bool
	}
)

// LoadPhoneEncryptionConfig 加载手机号加密配置到缓存
func LoadPhoneEncryptionConfig(ctx *ctx.Context) error {
	enabled, err := GetPhoneEncryptionEnabled(ctx)
	if err != nil {
		return errors.WithMessage(err, "failed to get phone encryption enabled")
	}

	privateKey, publicKey, password, err := GetRSAKeys(ctx)
	if err != nil {
		return errors.WithMessage(err, "failed to get RSA keys")
	}

	phoneEncryptionCache.Lock()
	defer phoneEncryptionCache.Unlock()

	phoneEncryptionCache.enabled = enabled
	phoneEncryptionCache.privateKey = privateKey
	phoneEncryptionCache.publicKey = publicKey
	phoneEncryptionCache.password = password
	phoneEncryptionCache.loaded = true

	logger.Debugf("Phone encryption config loaded: enabled=%v", enabled)
	return nil
}

// GetPhoneEncryptionConfigFromCache 从缓存获取手机号加密配置
func GetPhoneEncryptionConfigFromCache() (enabled bool, publicKey []byte, privateKey []byte, password string, loaded bool) {
	phoneEncryptionCache.RLock()
	defer phoneEncryptionCache.RUnlock()

	return phoneEncryptionCache.enabled,
		phoneEncryptionCache.publicKey,
		phoneEncryptionCache.privateKey,
		phoneEncryptionCache.password,
		phoneEncryptionCache.loaded
}

// RefreshPhoneEncryptionCache 刷新缓存（在修改配置后调用）
func RefreshPhoneEncryptionCache(ctx *ctx.Context) error {
	return LoadPhoneEncryptionConfig(ctx)
}

// InitSalt generate random salt
func InitSalt(ctx *ctx.Context) {
	val, err := ConfigsGet(ctx, SALT)
	if err != nil {
		log.Fatalln("init salt in mysql", err)
	}

	if val != "" {
		return
	}

	content := fmt.Sprintf("%s%d%d%s", runner.Hostname, os.Getpid(), time.Now().UnixNano(), str.RandLetters(6))
	salt := str.MD5(content)
	err = ConfigsSet(ctx, SALT, salt)
	if err != nil {
		log.Fatalln("init salt in mysql", err)
	}

}
func InitRSAPassWord(ctx *ctx.Context) (string, error) {

	val, err := ConfigsGet(ctx, RSA_PASSWORD)
	if err != nil {
		return "", errors.WithMessage(err, "failed to get rsa password")
	}
	if val != "" {
		return val, nil
	}
	content := fmt.Sprintf("%s%d%d%s", runner.Hostname, os.Getpid(), time.Now().UnixNano(), str.RandLetters(6))
	pwd := str.MD5(content)
	err = ConfigsSet(ctx, RSA_PASSWORD, pwd)
	if err != nil {
		return "", errors.WithMessage(err, "failed to set rsa password")
	}

	// Re-read so all center instances converge on the same value.
	val, err = ConfigsGet(ctx, RSA_PASSWORD)
	if err != nil {
		return "", errors.WithMessage(err, "failed to get rsa password after set")
	}
	return val, nil
}

func ConfigsGet(ctx *ctx.Context, ckey string) (string, error) { //select built-in type configs
	if IsSigningKeyConfig(ckey) {
		return "", nil
	}
	if !ctx.IsCenter {
		s, err := poster.GetByUrls[string](ctx, "/v1/n9e/config?key="+ckey)
		return s, err
	}

	var lst []string
	query := builtinConfigByKey(DB(ctx).Model(&Configs{}), ckey)
	if ckey == PasswordPolicyConfigKey {
		query = query.Where("password_policy_slot = ?", trustedPasswordPolicySlot)
	}
	err := query.Order("id").Pluck("cval", &lst).Error
	if err != nil {
		return "", errors.WithMessage(err, "failed to query configs")
	}

	if len(lst) > 0 {
		return lst[0], nil
	}

	return "", nil
}

func ConfigsGetAll(ctx *ctx.Context) ([]*Configs, error) { // select built-in type configs
	if !ctx.IsCenter {
		lst, err := poster.GetByUrls[[]*Configs](ctx, "/v1/n9e/all-configs")
		return lst, err
	}

	var lst []*Configs
	err := withoutSigningKeyConfigs(DB(ctx).Model(&Configs{})).Select("id, ckey, cval").
		Where("ckey != ?", "").
		Where(configExternalEq(0)).
		Find(&lst).Error
	if err != nil {
		return nil, errors.WithMessage(err, "failed to query configs")
	}

	return lst, nil
}

func ConfigsSet(ctx *ctx.Context, ckey, cval string) error {
	return ConfigsSetWithUname(ctx, ckey, cval, "default")
}
func ConfigsSetWithUname(origin *ctx.Context, ckey, cval, uName string) error { //built-in
	if IsSigningKeyConfig(ckey) {
		return errors.New("signing keys are managed by the server")
	}
	if ckey == PasswordPolicyConfigKey {
		if _, err := parsePasswordPolicy(cval); err != nil {
			return err
		}
		return localAuthTransaction(origin, func(tx *ctx.Context) error {
			now := time.Now().Unix()
			slot := trustedPasswordPolicySlot
			var current Configs
			db := DB(tx)
			err := db.Where("password_policy_slot = ?", slot).Take(&current).Error
			if err == nil {
				current.Cval, current.UpdateBy, current.UpdateAt = cval, uName, now
				return db.Model(&current).Select("Cval", "UpdateBy", "UpdateAt").Updates(&current).Error
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			// The singleton is locked and the slot is unique. Use a genuine
			// create or update so the audit callback classifies it correctly.
			return db.Create(&Configs{
				Ckey: ckey, Cval: cval, PasswordPolicySlot: &slot,
				CreateBy: uName, UpdateBy: uName, CreateAt: now, UpdateAt: now,
			}).Error
		})
	}
	num, err := Count(builtinConfigByKey(DB(origin).Model(&Configs{}), ckey))
	if err != nil {
		return errors.WithMessage(err, "failed to count configs")
	}
	now := time.Now().Unix()
	if num == 0 {
		// insert
		err = DB(origin).Create(&Configs{
			Ckey:     ckey,
			Cval:     cval,
			CreateBy: uName,
			UpdateBy: uName,
			CreateAt: now,
			UpdateAt: now,
		}).Error
	} else {
		// update
		err = builtinConfigByKey(DB(origin).Model(&Configs{}), ckey).Updates(map[string]interface{}{
			"cval":      cval,
			"update_by": uName,
			"update_at": now,
		}).Error
	}

	return err
}

func ConfigsGetFlashDutyAppKey(ctx *ctx.Context) (string, error) {
	configs, err := ConfigsSelectByCkey(ctx, "flashduty_app_key")
	if err != nil {
		return "", err
	}
	if len(configs) == 0 || configs[0].Cval == "" {
		return "", errors.New("flashduty_app_key is empty")
	}
	// Encrypted equals 1 means the value is encrypted
	if configs[0].Encrypted == 1 {
		privateKeyVal, err1 := ConfigsGet(ctx, RSA_PRIVATE_KEY)
		passwordVal, err2 := ConfigsGet(ctx, RSA_PASSWORD)
		if err1 != nil || err2 != nil {
			return "", errors.New("failed to load RSA credentials from config")
		}
		decryptMap, decryptErr := ConfigUserVariableGetDecryptMap(ctx, []byte(privateKeyVal), passwordVal)
		if decryptErr != nil {
			return "", decryptErr
		}
		if val, ok := decryptMap["flashduty_app_key"]; ok {
			return val, nil
		} else {
			return "", errors.New("flashduty_app_key is empty")
		}
	}
	return configs[0].Cval, nil
}

func ConfigsGetSiteInfo(ctx *ctx.Context) (string, error) {
	configs, err := ConfigsSelectByCkey(ctx, "site_info")
	if err != nil {
		return "", err
	}
	if len(configs) == 0 || configs[0].Cval == "" {
		return "", errors.New("site_info is empty")
	}
	return configs[0].Cval, nil
}

func ConfigsGetSiteUrl(ctx *ctx.Context) (string, error) {
	siteInfo, err := ConfigsGetSiteInfo(ctx)
	if err != nil {
		return "", err
	}
	// 转为json获取其中的site_url字段
	var siteInfoMap map[string]interface{}
	err = json.Unmarshal([]byte(siteInfo), &siteInfoMap)
	if err != nil {
		return "", errors.WithMessage(err, "failed to unmarshal site_info")
	}
	siteUrl, ok := siteInfoMap["site_url"].(string)
	if !ok || siteUrl == "" {
		return "", errors.New("site_url is empty in site_info")
	}
	return siteUrl, nil
}

// GetPhoneEncryptionEnabled 获取手机号加密是否开启
func GetPhoneEncryptionEnabled(ctx *ctx.Context) (bool, error) {
	val, err := ConfigsGet(ctx, PHONE_ENCRYPTION_ENABLED)
	if err != nil {
		return false, err
	}
	return val == "true" || val == "1", nil
}

// SetPhoneEncryptionEnabled 设置手机号加密开关
func SetPhoneEncryptionEnabled(ctx *ctx.Context, enabled bool) error {
	val := "false"
	if enabled {
		val = "true"
	}
	return ConfigsSet(ctx, PHONE_ENCRYPTION_ENABLED, val)
}

// GetRSAKeys 获取RSA密钥对
func GetRSAKeys(ctx *ctx.Context) (privateKey []byte, publicKey []byte, password string, err error) {
	privateKeyVal, err := ConfigsGet(ctx, RSA_PRIVATE_KEY)
	if err != nil {
		return nil, nil, "", errors.WithMessage(err, "failed to get RSA private key")
	}
	publicKeyVal, err := ConfigsGet(ctx, RSA_PUBLIC_KEY)
	if err != nil {
		return nil, nil, "", errors.WithMessage(err, "failed to get RSA public key")
	}
	passwordVal, err := ConfigsGet(ctx, RSA_PASSWORD)
	if err != nil {
		return nil, nil, "", errors.WithMessage(err, "failed to get RSA password")
	}
	return []byte(privateKeyVal), []byte(publicKeyVal), passwordVal, nil
}

func ConfigsSelectByCkey(ctx *ctx.Context, ckey string) ([]Configs, error) {
	if !ctx.IsCenter {
		return []Configs{}, nil
	}

	var objs []Configs
	err := withoutSigningKeyConfigs(DB(ctx)).Where("ckey=?", ckey).Find(&objs).Error
	if err != nil {
		return nil, errors.WithMessage(err, "failed to select conf")
	}
	return objs, nil
}

func ConfigGet(ctx *ctx.Context, id int64) (*Configs, error) {
	var objs []*Configs
	err := withoutSigningKeyConfigs(DB(ctx)).Where("id=?", id).Find(&objs).Error
	if err != nil {
		return nil, err
	}
	if len(objs) == 0 {
		return nil, nil
	}
	return objs[0], nil
}

func ConfigsGets(ctx *ctx.Context, prefix string, limit, offset int) ([]*Configs, error) {
	var objs []*Configs
	session := withoutSigningKeyConfigs(DB(ctx))
	if prefix != "" {
		session = session.Where("ckey like ?", prefix+"%")
	}

	err := session.Order("id desc").Limit(limit).Offset(offset).Find(&objs).Error
	return objs, err
}

func (c *Configs) Add(origin *ctx.Context) error {
	if c.External == 0 && c.Ckey == PasswordPolicyConfigKey {
		return localAuthTransaction(origin, func(tx *ctx.Context) error { return c.add(tx) })
	}
	return c.add(origin)
}

func configByKey(db *gorm.DB, key string, external int) *gorm.DB {
	if external == 0 {
		return builtinConfigByKey(db, key)
	}
	return db.Where("ckey = ?", key).Where(configExternalEq(external))
}

func (c *Configs) add(ctx *ctx.Context) error {
	if IsSigningKeyConfig(c.Ckey) {
		return errors.New("signing keys are managed by the server")
	}
	slot, err := validatedPolicySlot(c.Ckey, c.Cval, c.External)
	if err != nil {
		return err
	}
	num, err := Count(configByKey(DB(ctx).Model(&Configs{}), c.Ckey, c.External))
	if err != nil {
		return errors.WithMessage(err, "failed to count configs")
	}
	if num > 0 {
		return errors.New("key is exists")
	}

	// insert
	err = DB(ctx).Create(&Configs{
		Ckey:               c.Ckey,
		Cval:               c.Cval,
		External:           c.External,
		CreateBy:           c.CreateBy,
		UpdateBy:           c.CreateBy,
		CreateAt:           c.CreateAt,
		UpdateAt:           c.CreateAt,
		PasswordPolicySlot: slot,
	}).Error
	return err
}

func (c *Configs) Update(origin *ctx.Context) error {
	return localAuthTransaction(origin, func(tx *ctx.Context) error {
		return c.update(tx)
	})
}

func (c *Configs) update(ctx *ctx.Context) error {
	var current Configs
	db := DB(ctx)
	if db.Dialector.Name() != "sqlite" {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := db.Where("id = ?", c.Id).Take(&current).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if IsSigningKeyConfig(current.Ckey) || IsSigningKeyConfig(c.Ckey) {
		return errors.New("signing keys are managed by the server")
	}
	key, value, external := c.Ckey, c.Cval, c.External
	if key == "" {
		key = current.Ckey
	}
	if value == "" {
		value = current.Cval
	}
	if external == 0 {
		external = current.External
	}
	slot, err := validatedPolicySlot(key, value, external)
	if err != nil {
		return err
	}
	num, err := Count(configByKey(DB(ctx).Model(&Configs{}), key, external).Where("id <> ?", c.Id))
	if err != nil {
		return errors.WithMessage(err, "failed to count configs")
	}
	if num > 0 {
		return errors.New("key is exists")
	}
	pending := *c
	if slot != nil {
		pending.Ckey = key
		pending.Cval = value
		pending.CreateAt, pending.CreateBy = current.CreateAt, current.CreateBy
	}
	pending.PasswordPolicySlot = slot
	if err := DB(ctx).Model(&Configs{}).Where("id = ?", c.Id).Updates(&pending).Error; err != nil {
		return err
	}
	if slot == nil && current.PasswordPolicySlot != nil {
		return DB(ctx).Model(&Configs{}).Where("id = ?", c.Id).UpdateColumn("password_policy_slot", nil).Error
	}
	return nil
}

func ConfigsDel(origin *ctx.Context, ids []int64) error {
	return localAuthTransaction(origin, func(tx *ctx.Context) error {
		return withoutSigningKeyConfigs(DB(tx)).Where("id in ?", ids).Delete(&Configs{}).Error
	})
}

func ConfigsGetUserVariable(context *ctx.Context) ([]Configs, error) {
	var objs []Configs
	tx := withoutSigningKeyConfigs(DB(context)).Where(configExternalEq(ConfigExternal)).Order("id desc")
	err := tx.Find(&objs).Error
	if err != nil {
		return nil, errors.WithMessage(err, "failed to gets user variable")
	}

	return objs, nil
}

func ConfigsUserVariableInsert(context *ctx.Context, conf Configs) error {
	conf.External = ConfigExternal
	conf.Id = 0
	err := userVariableCheck(context, conf.Ckey, conf.Id, "")
	if err != nil {
		return err
	}

	return DB(context).Create(&conf).Error
}

func ConfigsUserVariableUpdate(context *ctx.Context, conf Configs) error {
	configOld, _ := ConfigGet(context, conf.Id)
	if configOld == nil || configOld.External != ConfigExternal { //not valid id
		return fmt.Errorf("not valid configs(id)")
	}

	err := userVariableCheck(context, conf.Ckey, conf.Id, configOld.Ckey)
	if err != nil {
		return err
	}

	return DB(context).Model(&Configs{Id: conf.Id}).Select(
		"ckey", "cval", "note", "encrypted", "update_by", "update_at").Updates(conf).Error
}

// TplReservedKeys 是通知媒介模板渲染上下文中的内置顶层 key
// （见 alert/sender/provider.buildNotifyTplData），用户变量不能占用这些名字。
// 导出是为了让 provider 包用一条测试锁住两边的一致性——models 不能反向 import provider。
var TplReservedKeys = []string{"tpl", "event", "events", "params", "sendto", "sendtos"}

func isCStyleIdentifier(str string) bool {
	regex := regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	return regex.MatchString(str)
}

// oldCkey 是这条变量在库里的现有名字，新建时传空串。保留字只在名字真的发生变化时才校验，
// 存量库里早于该校验写入的同名变量因此仍然能正常编辑其它字段。
func userVariableCheck(context *ctx.Context, ckey string, id int64, oldCkey string) error {
	var objs []*Configs
	var err error
	if IsSigningKeyConfig(ckey) {
		return errors.New("signing keys are managed by the server")
	}
	if !isCStyleIdentifier(ckey) {
		return fmt.Errorf("invalid key(%q), please use ^[a-zA-Z_][a-zA-Z0-9_]*$ ", ckey)
	}

	//  reserved words
	words := []string{"Scheme", "Host", "Hostname", "Port", "Path", "Query", "Fragment"}
	for _, word := range words {
		if ckey == word {
			return fmt.Errorf("invalid key(%q), reserved words, please use other key", ckey)
		}
	}

	// 通知媒介的模板上下文里这些是内置顶层 key，同名变量在渲染时会被内置值盖掉、
	// 静默失效，所以取名时就拦下来。
	if ckey != oldCkey {
		for _, word := range TplReservedKeys {
			if ckey == word {
				return fmt.Errorf("invalid key(%q), reserved words, please use other key", ckey)
			}
		}
	}

	if id != 0 { //update
		err = DB(context).
			Where("id <> ? AND ckey = ?", id, ckey).
			Where(configExternalEq(ConfigExternal)).
			Find(&objs).Error
	} else {
		err = DB(context).
			Where("ckey = ?", ckey).
			Where(configExternalEq(ConfigExternal)).
			Find(&objs).Error
	}
	if err != nil {
		return err
	}
	if len(objs) == 0 {
		return nil
	}
	return fmt.Errorf("duplicate ckey value found: %s", ckey)
}

func ConfigsUserVariableStatistics(context *ctx.Context) (*Statistics, error) {
	if !context.IsCenter {
		return poster.GetByUrls[*Statistics](context, "/v1/n9e/statistic?name=user_variable")
	}

	session := DB(context).Model(&Configs{}).Select(
		"count(*) as total", "max(update_at) as last_updated").
		Where(configExternalEq(ConfigExternal))

	var stats []*Statistics
	err := session.Find(&stats).Error
	if err != nil {
		return nil, err
	}
	return stats[0], nil
}

func ConfigUserVariableGetDecryptMap(context *ctx.Context, privateKey []byte, passWord string) (map[string]string, error) {

	if !context.IsCenter {
		ret, err := poster.GetByUrls[map[string]string](context, "/v1/n9e/user-variable/decrypt")
		if err != nil {
			return nil, err
		}
		return ret, nil
	}
	lst, err := ConfigsGetUserVariable(context)
	if err != nil {
		return nil, err
	}
	ret := make(map[string]string, len(lst))
	for i := 0; i < len(lst); i++ {
		if lst[i].Encrypted != ConfigEncrypted {
			ret[lst[i].Ckey] = lst[i].Cval
		} else {
			decCval, decErr := secu.Decrypt(lst[i].Cval, privateKey, passWord)
			if decErr != nil {
				logger.Errorf("RSA Decrypt failed: %v. Ckey: %s", decErr, lst[i].Ckey)
				decCval = ""
			}
			ret[lst[i].Ckey] = decCval
		}
	}

	return ret, nil
}

func ConfigCvalStatistics(context *ctx.Context) (*Statistics, error) {
	if !context.IsCenter {
		return poster.GetByUrls[*Statistics](context, "/v1/n9e/statistic?name=cval")
	}

	session := DB(context).Model(&Configs{}).Select("count(*) as total",
		"max(update_at) as last_updated").
		Where("ckey != ?", "").
		Where(configExternalEq(0)) // built-in config

	var stats []*Statistics
	err := session.Find(&stats).Error
	if err != nil {
		return nil, err
	}
	return stats[0], nil
}
