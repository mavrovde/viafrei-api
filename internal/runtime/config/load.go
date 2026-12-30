package config

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/number"
	"github.com/mavrovde/viafrei-api/internal/invariant"
)

// ExitCode is the process exit status for a configuration error.
const ExitCode = 78 // EX_CONFIG from sysexits.h

// Options controls one load.
type Options struct {
	// Environ is the environment, in os.Environ form. Nil means no variables.
	Environ []string
	// File is a YAML file path; empty means the value of VFAPI_CONFIG_FILE,
	// if set.
	File string
	// RequireSecrets makes a missing required secret (db.url) a violation.
	// Commands that never touch storage (openapi, config docs) leave it off.
	RequireSecrets bool
}

// Errors lists every violation found by one load (CFG-003).
type Errors []string

func (e Errors) Error() string {
	return "configuration refused:\n  - " + strings.Join(e, "\n  - ")
}

// Load builds the configuration from defaults, the optional file and the
// environment, then validates it. On any violation it returns Errors naming
// every key at fault; the values of secrets never appear in them.
func Load(opts Options) (*Config, error) {
	fields := Fields()
	known := make(map[string]Field, len(fields))
	byEnv := make(map[string]Field, len(fields))
	for _, f := range fields {
		known[f.Key] = f
		byEnv[f.Env] = f
	}
	var errs Errors
	k := koanf.New(".")

	defaults := make(map[string]any, len(fields))
	for _, f := range fields {
		if f.Type != "secret" {
			defaults[f.Key] = f.Default
		}
	}
	// A map provider without a parser cannot fail.
	invariant.Check(k.Load(confmap.Provider(defaults, "."), nil))

	// stated are the keys the file or the environment sets.
	stated := map[string]bool{}
	env := parseEnviron(opts.Environ)
	path := opts.File
	if path == "" {
		path = env[FileEnv]
	}
	if path != "" {
		kf := koanf.New(".")
		if err := kf.Load(file.Provider(path), yaml.Parser()); err != nil {
			errs = append(errs, fmt.Sprintf("config file: cannot read %q: %v", path, err))
		} else {
			for _, key := range kf.Keys() {
				f, ok := known[key]
				switch {
				case !ok:
					errs = append(errs, fmt.Sprintf("%s: unknown key in the config file", key))
				case f.Secret:
					errs = append(errs, fmt.Sprintf("%s: is a secret and may not be set in the config file; use %s or %s_FILE", key, f.Env, f.Env))
				default:
					_ = k.Set(key, kf.Get(key))
					stated[key] = true
				}
			}
		}
	}

	secrets := map[string]string{}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if !strings.HasPrefix(name, EnvPrefix) || name == FileEnv {
			continue
		}
		value := env[name]
		if f, ok := byEnv[name]; ok {
			if f.Secret {
				secrets[f.Key] = value
			} else {
				_ = k.Set(f.Key, value)
				stated[f.Key] = true
			}
			continue
		}
		if base, isFile := strings.CutSuffix(name, "_FILE"); isFile {
			if f, ok := byEnv[base]; ok && f.Secret {
				if _, both := env[base]; both {
					errs = append(errs, fmt.Sprintf("%s: set by both %s and %s; set one of them", f.Key, base, name))
					continue
				}
				b, err := os.ReadFile(value) // #nosec G304 -- the operator names the secret file
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s: cannot read the secret file named by %s", f.Key, name))
					continue
				}
				secrets[f.Key] = strings.TrimSpace(string(b))
				continue
			}
		}
		errs = append(errs, fmt.Sprintf("%s: unknown environment variable", name))
	}

	cfg := &Config{}
	root := reflect.ValueOf(cfg).Elem()
	unparsed := map[string]bool{}
	for _, f := range fields {
		dst := root.FieldByIndex(f.index)
		if f.Secret {
			dst.Set(reflect.ValueOf(NewSecret(secrets[f.Key])))
			continue
		}
		if err := assign(dst, f.Type, k.Get(f.Key)); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", f.Key, err))
			unparsed[f.Key] = true
		}
	}

	// Bounds are checked for every key that parsed; a key that did not parse
	// is already named, and its zero value would only add noise.
	for _, e := range validate(cfg, known) {
		if key, _, _ := strings.Cut(e, ":"); !unparsed[key] {
			errs = append(errs, e)
		}
	}
	if len(unparsed) == 0 {
		// Nobody set it: it is no more than the room it counts in.
		if !stated["db.kept_places_max_bytes"] {
			cfg.DB.KeptPlacesMaxBytes = min(cfg.DB.KeptPlacesMaxBytes, cfg.DB.KeptMaxBytes)
		}
		errs = append(errs, crossField(cfg)...)
	}
	if opts.RequireSecrets && !cfg.DB.URL.IsSet() {
		errs = append(errs, fmt.Sprintf("db.url: required; set %s or %s_FILE", EnvName("db.url"), EnvName("db.url")))
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return cfg, nil
}

// Defaults returns the configuration with every default and no secret.
func Defaults() *Config {
	// TestDefaultsValidate holds the declaration to this.
	return invariant.Must(Load(Options{}))
}

func parseEnviron(environ []string) map[string]string {
	env := make(map[string]string, len(environ))
	for _, kv := range environ {
		if name, value, ok := strings.Cut(kv, "="); ok {
			env[name] = value
		}
	}
	return env
}

func assign(dst reflect.Value, typ string, raw any) error {
	switch typ {
	case "duration":
		var d time.Duration
		switch v := raw.(type) {
		case string:
			parsed, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("%q is not a duration (for example 500ms, 2s, 5m)", v)
			}
			d = parsed
		default:
			return fmt.Errorf("%v is not a duration; write it with a unit, for example 2s", raw)
		}
		dst.SetInt(int64(d))
	case "int":
		switch v := raw.(type) {
		case string:
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("%q is not a whole number", v)
			}
			dst.SetInt(int64(n))
		case int:
			dst.SetInt(int64(v))
		case float64:
			if v != float64(int64(v)) {
				return fmt.Errorf("%v is not a whole number", v)
			}
			dst.SetInt(int64(v))
		default:
			return fmt.Errorf("%v is not a whole number", raw)
		}
	case "float":
		switch v := raw.(type) {
		case string:
			x, err := number.ParseFinite(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("%q is not a number", v)
			}
			dst.SetFloat(x)
		case float64:
			// A YAML .nan or .inf arrives here as a float, not as text.
			if !number.Finite(v) {
				return fmt.Errorf("%v is not a number", v)
			}
			dst.SetFloat(v)
		case int:
			dst.SetFloat(float64(v))
		default:
			return fmt.Errorf("%v is not a number", raw)
		}
	case "bool":
		switch v := raw.(type) {
		case string:
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("%q is not true or false", v)
			}
			dst.SetBool(b)
		case bool:
			dst.SetBool(v)
		default:
			return fmt.Errorf("%v is not true or false", raw)
		}
	case "list":
		var items []string
		switch v := raw.(type) {
		case string:
			for item := range strings.SplitSeq(v, ",") {
				if item = strings.TrimSpace(item); item != "" {
					items = append(items, item)
				}
			}
		case []any:
			for _, item := range v {
				s, ok := item.(string)
				if !ok {
					return fmt.Errorf("list item %v is not text", item)
				}
				items = append(items, s)
			}
		default:
			return fmt.Errorf("%v is not a list", raw)
		}
		dst.Set(reflect.ValueOf(items))
	default:
		s, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%v is not text", raw)
		}
		dst.SetString(s)
	}
	return nil
}

var contractVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)

func newValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	v.RegisterTagNameFunc(func(f reflect.StructField) string { return f.Tag.Get("koanf") })
	_ = v.RegisterValidation("contract_version", func(fl validator.FieldLevel) bool {
		return contractVersionPattern.MatchString(fl.Field().String())
	})
	_ = v.RegisterValidation("header_name", func(fl validator.FieldLevel) bool {
		return headerNamePattern.MatchString(fl.Field().String())
	})
	_ = v.RegisterValidation("key_prefix", func(fl validator.FieldLevel) bool {
		return keyPrefixPattern.MatchString(fl.Field().String())
	})
	_ = v.RegisterValidation("rfc3339", func(fl validator.FieldLevel) bool {
		_, err := time.Parse(time.RFC3339, fl.Field().String())
		return err == nil
	})
	return v
}

// keyPrefixPattern is the form of a key prefix: two groups of lowercase
// letters or digits, each closed by an underscore.
var keyPrefixPattern = regexp.MustCompile(`^[a-z0-9]{1,5}_[a-z0-9]{1,5}_$`)

// MinPepperBytes is the shortest accepted MAC pepper.
const MinPepperBytes = 32

func validate(cfg *Config, known map[string]Field) Errors {
	err := newValidator().Struct(cfg)
	if err == nil {
		return nil
	}
	// Struct on a *Config fails only with ValidationErrors; anything else
	// would be a broken invariant, not a configuration fault.
	var verrs validator.ValidationErrors
	invariant.Check(asValidation(err, &verrs))
	var out Errors
	for _, fe := range verrs {
		key := fe.Namespace()
		if _, rest, ok := strings.Cut(key, "."); ok {
			key = rest
		}
		f := known[key]
		out = append(out, fmt.Sprintf("%s: %s (bounds: %s)", key, describe(fe), Bounds(f)))
	}
	return out
}

func asValidation(err error, verrs *validator.ValidationErrors) error {
	if errors.As(err, verrs) {
		return nil
	}
	return err
}

func describe(fe validator.FieldError) string {
	switch fe.Tag() {
	case "min":
		return "below the minimum " + fe.Param()
	case "max":
		return "above the maximum " + fe.Param()
	case "oneof":
		return "not one of " + fe.Param()
	case "required":
		return "required"
	default:
		return "fails the " + fe.Tag() + " rule"
	}
}

// lockIdle is how long the database lets the translation writer's
// transaction idle before it ends it.
const lockIdle = 10 * time.Second

// crossField checks the rules between keys (CFG-004).
func crossField(c *Config) Errors {
	var out Errors
	if c.DB.RarePoolMax >= c.DB.PoolMax {
		out = append(out, fmt.Sprintf("db.rare_pool_max: %d leaves the requests' pool no connection of db.pool_max %d", c.DB.RarePoolMax, c.DB.PoolMax))
	} else if c.DB.PoolMin > c.DB.RequestConns() {
		out = append(out, fmt.Sprintf("db.pool_min: %d is larger than the requests' pool, db.pool_max %d less db.rare_pool_max %d", c.DB.PoolMin, c.DB.PoolMax, c.DB.RarePoolMax))
	}
	if c.DB.MaxConnIdle < c.DB.MaxConnLifetime {
		out = append(out, fmt.Sprintf("db.max_conn_idle: %s is shorter than db.max_conn_lifetime %s", c.DB.MaxConnIdle, c.DB.MaxConnLifetime))
	}
	if c.Deadline.Reserve >= c.Deadline.Request {
		out = append(out, fmt.Sprintf("deadline.reserve: %s must be less than deadline.request %s", c.Deadline.Reserve, c.Deadline.Request))
	}
	if c.Health.ReadyTimeout > c.Deadline.Request {
		out = append(out, fmt.Sprintf("health.ready_timeout: %s is longer than deadline.request %s", c.Health.ReadyTimeout, c.Deadline.Request))
	}
	if c.DB.StatementTimeoutFloor >= c.Deadline.Request-c.Deadline.Reserve {
		out = append(out, fmt.Sprintf("db.statement_timeout_floor: %s leaves no budget inside deadline.request minus deadline.reserve", c.DB.StatementTimeoutFloor))
	}
	// The parts of a composed answer run one after the other, so every part's
	// sub-deadline together must fit in the request's budget (FR-BRIEF-003).
	if parts := len(features.Parts); c.Compose.PartDeadline*time.Duration(parts) > c.Deadline.Request-c.Deadline.Reserve {
		out = append(out, fmt.Sprintf("compose.part_deadline: %s × %d parts is longer than deadline.request minus deadline.reserve", c.Compose.PartDeadline, parts))
	}
	// The parts along a motorway run side by side, each within its
	// sub-deadline, inside the request's budget.
	if c.Compose.AlongPartDeadline >= c.Deadline.Request-c.Deadline.Reserve {
		out = append(out, fmt.Sprintf("compose.along_part_deadline: %s is not shorter than deadline.request minus deadline.reserve", c.Compose.AlongPartDeadline))
	}
	if c.Compose.CardsTimeMin > c.Deadline.Request-c.Deadline.Reserve {
		out = append(out, fmt.Sprintf("compose.cards_time_min: %s is longer than deadline.request minus deadline.reserve", c.Compose.CardsTimeMin))
	}
	// A price is ranked first while it is fresh and at all while it is
	// current: a fresh one that is not current would be neither.
	if c.Fuel.PriceFresh > c.Fuel.PriceCurrent {
		out = append(out, fmt.Sprintf("fuel.price_fresh: %s is longer than fuel.price_current %s", c.Fuel.PriceFresh, c.Fuel.PriceCurrent))
	}
	// A near list read again less often than it ends is no list; without the
	// keepers (db.kept_refresh_at 0s) none is kept.
	if near := c.DB.KeptNearRefreshAt; c.DB.KeptRefreshAt > 0 && near > 0 && near < c.DB.KeptTick {
		out = append(out, fmt.Sprintf("db.kept_near_refresh_at: %s is shorter than db.kept_tick %s (0s keeps no list)", near, c.DB.KeptTick))
	}
	if c.DB.KeptRoadsStaleFor < c.DB.KeptRoadsRefreshAt {
		out = append(out, fmt.Sprintf("db.kept_roads_stale_for: %s is shorter than db.kept_roads_refresh_at %s", c.DB.KeptRoadsStaleFor, c.DB.KeptRoadsRefreshAt))
	}
	if c.DB.KeptRetryMax < c.DB.KeptTick {
		out = append(out, fmt.Sprintf("db.kept_retry_max: %s is shorter than db.kept_tick %s", c.DB.KeptRetryMax, c.DB.KeptTick))
	}
	if c.DB.KeptIndexSpread >= c.DB.KeptIndexRefreshAt {
		out = append(out, fmt.Sprintf("db.kept_index_spread: %s is not shorter than db.kept_index_refresh_at %s", c.DB.KeptIndexSpread, c.DB.KeptIndexRefreshAt))
	}
	if c.DB.KeptIndexStaleFor < c.DB.KeptIndexRefreshAt {
		out = append(out, fmt.Sprintf("db.kept_index_stale_for: %s is shorter than db.kept_index_refresh_at %s", c.DB.KeptIndexStaleFor, c.DB.KeptIndexRefreshAt))
	}
	if c.DB.KeptPlacesMaxEntries > 0 && c.DB.KeptPlacesMaxBytes > c.DB.KeptMaxBytes {
		out = append(out, fmt.Sprintf("db.kept_places_max_bytes: %d is more than db.kept_max_bytes %d", c.DB.KeptPlacesMaxBytes, c.DB.KeptMaxBytes))
	}
	out = append(out, crossFieldAuth(c)...)
	out = append(out, crossFieldCache(c)...)
	out = append(out, crossFieldBudget(c)...)
	out = append(out, crossFieldAdmin(c)...)
	out = append(out, crossFieldCallers(c)...)
	out = append(out, crossFieldClock(c)...)
	return append(out, crossFieldTiers(c)...)
}

// crossFieldBudget keeps the shared budget usable: a read below the
// critical tier needs at least one slot, and a wait for a slot must end
// inside the deadline (NFR-CAP-002).
func crossFieldBudget(c *Config) Errors {
	var out Errors
	b := c.DB.SharedBudget
	if b.Slots > 0 && b.CriticalReserved >= b.Slots {
		out = append(out, fmt.Sprintf("db.shared_budget.critical_reserved: %d leaves no slot of db.shared_budget.slots %d to the other tiers", b.CriticalReserved, b.Slots))
	}
	if b.MaxWait >= c.Deadline.Request {
		out = append(out, fmt.Sprintf("db.shared_budget.max_wait: %s must be less than deadline.request %s", b.MaxWait, c.Deadline.Request))
	}
	return out
}

// crossFieldTiers holds the admission tiers inside the permit pool and the
// deadline (RATE-008, RATE-009).
func crossFieldTiers(c *Config) Errors {
	var out Errors
	t := c.Tiers
	// The permits are the requests' pool (db.pool_max less db.rare_pool_max).
	if r := t.Critical.Reserved + t.Standard.Reserved + t.Bulk.Reserved; r > c.DB.RequestConns() {
		out = append(out, fmt.Sprintf("tiers.*.reserved: %d reserved permits are more than the %d of db.pool_max %d less db.rare_pool_max %d", r, c.DB.RequestConns(), c.DB.PoolMax, c.DB.RarePoolMax))
	}
	if t.Bulk.MaxInflight > c.DB.RequestConns() {
		out = append(out, fmt.Sprintf("tiers.bulk.max_inflight: %d is more than the %d permits of db.pool_max %d less db.rare_pool_max %d", t.Bulk.MaxInflight, c.DB.RequestConns(), c.DB.PoolMax, c.DB.RarePoolMax))
	}
	if t.PerKeyInflight > c.DB.RequestConns() {
		out = append(out, fmt.Sprintf("tiers.per_key_inflight: %d is more than the %d permits of db.pool_max %d less db.rare_pool_max %d", t.PerKeyInflight, c.DB.RequestConns(), c.DB.PoolMax, c.DB.RarePoolMax))
	}
	if c.Admission.CardsInflight > t.PerKeyInflight {
		out = append(out, fmt.Sprintf("admission.cards_inflight: %d is more than tiers.per_key_inflight %d", c.Admission.CardsInflight, t.PerKeyInflight))
	}
	if c.DB.WarmConnections > c.DB.RequestConns() {
		out = append(out, fmt.Sprintf("db.warm_connections: %d is more than the requests' pool, db.pool_max %d less db.rare_pool_max %d", c.DB.WarmConnections, c.DB.PoolMax, c.DB.RarePoolMax))
	}
	if r := c.Roads; r.SituationsDefault > r.SituationsMax {
		out = append(out, fmt.Sprintf("roads.situations_default: %d is more than roads.situations_max %d", r.SituationsDefault, r.SituationsMax))
	}
	if r := c.Roads; r.AroundRadiusMinM > r.AroundRadiusMaxM || r.AroundRadiusDefaultM < r.AroundRadiusMinM || r.AroundRadiusDefaultM > r.AroundRadiusMaxM {
		out = append(out, fmt.Sprintf("roads.around_radius_default_m: %d is not within roads.around_radius_min_m %d and roads.around_radius_max_m %d", r.AroundRadiusDefaultM, r.AroundRadiusMinM, r.AroundRadiusMaxM))
	}
	for _, k := range []struct {
		name      string
		base, cap int
	}{{"fuel", c.Spot.FuelBaseM, c.Spot.FuelCapM}, {"charging", c.Spot.ChargingBaseM, c.Spot.ChargingCapM},
		{"station_hub", c.Spot.StationHubBaseM, c.Spot.StationHubCapM}, {"station_mid", c.Spot.StationMidBaseM, c.Spot.StationMidCapM},
		{"station_halt", c.Spot.StationHaltBaseM, c.Spot.StationHaltCapM}, {"rest", c.Spot.RestBaseM, c.Spot.RestCapM}} {
		if k.base > k.cap {
			out = append(out, fmt.Sprintf("spot.%s_base_m: %d is more than spot.%s_cap_m %d", k.name, k.base, k.name, k.cap))
		}
	}
	// A rollout runs the new pod beside the old one: both pools fit in the
	// role's limit, and both writer pools in the API's share of the
	// translation writer's.
	if c.Translation.ServiceTimeout <= c.Translation.ServiceBudget {
		out = append(out, fmt.Sprintf("translation.service_timeout: %s is not more than translation.service_budget %s", c.Translation.ServiceTimeout, c.Translation.ServiceBudget))
	}
	if 2*c.Translation.WriterPoolMax > c.Translation.WriterConnectionShare {
		out = append(out, fmt.Sprintf("translation.writer_pool_max: %d is more than half of translation.writer_connection_share %d (a rollout runs two pods)", c.Translation.WriterPoolMax, c.Translation.WriterConnectionShare))
	}
	// A call to the translator begun just before the ask's end still ends
	// inside the transaction that holds the row's lock.
	if held := c.Translation.AskTime + c.Translation.Timeout; held >= lockIdle {
		out = append(out, fmt.Sprintf("translation.ask_time: %s and one translation.timeout %s are not less than the %s after which the database ends the transaction that holds the row", c.Translation.AskTime, c.Translation.Timeout, lockIdle))
	}
	// A shutdown lets a call begun just before it end.
	if c.Translation.DrainTimeout < c.Translation.Timeout {
		out = append(out, fmt.Sprintf("translation.drain_timeout: %s is less than translation.timeout %s (a call begun before the shutdown must be able to end)", c.Translation.DrainTimeout, c.Translation.Timeout))
	}
	if 2*(c.DB.PoolMax+c.DB.KeeperPoolMax+c.DB.StatusPoolMax) > c.DB.ReaderConnectionLimit {
		out = append(out, fmt.Sprintf("db.pool_max: %d with db.keeper_pool_max %d and db.status_pool_max %d is more than half of db.reader_connection_limit %d (a rollout runs two pods)", c.DB.PoolMax, c.DB.KeeperPoolMax, c.DB.StatusPoolMax, c.DB.ReaderConnectionLimit))
	}
	// A full service key (the MCP server's, on a critical-tier plan) leaves
	// the other keys one general share, so it never takes the permits the
	// site's keys read with (#168).
	if t.Critical.PerKeyInflight > 0 && t.Critical.PerKeyInflight+t.PerKeyInflight > c.DB.RequestConns() {
		out = append(out, fmt.Sprintf("tiers.critical.per_key_inflight: %d leaves less than one tiers.per_key_inflight share (%d) of the %d permits of db.pool_max %d less db.rare_pool_max %d to the other keys",
			t.Critical.PerKeyInflight, t.PerKeyInflight, c.DB.RequestConns(), c.DB.PoolMax, c.DB.RarePoolMax))
	}
	for _, w := range []struct {
		key  string
		wait time.Duration
	}{
		{"tiers.critical.queue_max_wait", t.Critical.QueueMaxWait},
		{"tiers.standard.queue_max_wait", t.Standard.QueueMaxWait},
		{"tiers.bulk.queue_max_wait", t.Bulk.QueueMaxWait},
	} {
		if w.wait >= c.Deadline.Request {
			out = append(out, fmt.Sprintf("%s: %s must be less than deadline.request %s", w.key, w.wait, c.Deadline.Request))
		}
	}
	return out
}

func crossFieldAuth(c *Config) Errors {
	var out Errors
	if c.Auth.KeyPrefixLive == c.Auth.KeyPrefixTest {
		out = append(out, "auth.key_prefix_test: equal to auth.key_prefix_live; the two environments need different prefixes")
	}
	if c.Auth.RevocationPropagation > c.Auth.KeyCacheTTL {
		out = append(out, fmt.Sprintf("auth.revocation_propagation: %s is longer than auth.key_cache_ttl %s", c.Auth.RevocationPropagation, c.Auth.KeyCacheTTL))
	}
	if c.Access.URL.IsSet() && !c.Auth.Pepper.IsSet() {
		out = append(out, fmt.Sprintf("auth.pepper: required with access.url; set %s or %s_FILE", EnvName("auth.pepper"), EnvName("auth.pepper")))
	}
	for _, p := range []struct {
		key string
		s   Secret
	}{{"auth.pepper", c.Auth.Pepper}, {"auth.pepper_previous", c.Auth.PepperPrevious}} {
		if p.s.IsSet() && len(p.s.Reveal()) < MinPepperBytes {
			out = append(out, fmt.Sprintf("%s: shorter than %d bytes", p.key, MinPepperBytes))
		}
	}
	if c.Auth.PepperPrevious.IsSet() && c.Auth.PepperPrevious.Reveal() == c.Auth.Pepper.Reveal() {
		out = append(out, "auth.pepper_previous: equal to auth.pepper; set it only during a rotation, to the old value")
	}
	return out
}

// crossFieldCache keeps one stored body inside the result cache's budget.
func crossFieldCache(c *Config) Errors {
	if c.Cache.MaxBytes > 0 && c.Cache.MaxEntryBytes > c.Cache.MaxBytes {
		return Errors{fmt.Sprintf("cache.max_entry_bytes: %d is more than cache.max_bytes %d", c.Cache.MaxEntryBytes, c.Cache.MaxBytes)}
	}
	return nil
}
