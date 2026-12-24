package conformance_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

var (
	fromLine   = regexp.MustCompile(`(?m)^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?`)
	pinnedFrom = regexp.MustCompile(`^[a-z0-9./-]+(:[A-Za-z0-9._-]+)?@sha256:[0-9a-f]{64}$`)
	secretWord = regexp.MustCompile(`(?i)(password|secret|token|api_?key|credential)`)
)

// dockerfileFindings lists every rule the Dockerfile breaks: an external base
// image not pinned by digest, a runtime stage that is not distroless,
// non-root and last, no licence label or licence files in it, or an
// ENV/ARG/LABEL naming a secret.
func dockerfileFindings(src string) []string {
	var out []string
	stages := map[string]bool{}
	matches := fromLine.FindAllStringSubmatch(src, -1)
	if len(matches) == 0 {
		return []string{"no FROM line read"}
	}
	for _, m := range matches {
		image, name := m[1], m[2]
		if !stages[image] && !pinnedFrom.MatchString(image) {
			out = append(out, "base image not pinned by digest: "+image)
		}
		if name != "" {
			stages[name] = true
		}
	}
	last := matches[len(matches)-1]
	if last[2] != "runtime" || !strings.HasPrefix(last[1], "gcr.io/distroless/static") || !strings.Contains(last[1], ":nonroot@") {
		out = append(out, "the last stage must be runtime, on distroless static nonroot")
	}
	runtime := src[strings.LastIndex(src, last[0]):]
	if !regexp.MustCompile(`(?m)^USER\s+nonroot(:nonroot)?\s*$`).MatchString(runtime) {
		out = append(out, "the runtime stage does not run as nonroot")
	}
	if !strings.Contains(runtime, `HEALTHCHECK`) || !strings.Contains(runtime, `"/app", "healthcheck"`) {
		out = append(out, "the runtime stage has no /app healthcheck")
	}
	if !strings.Contains(runtime, `org.opencontainers.image.source="https://github.com/mavrovde/viafrei-api"`) {
		out = append(out, "the runtime stage has no OCI source label")
	}
	if !strings.Contains(runtime, `org.opencontainers.image.licenses="Apache-2.0"`) {
		out = append(out, "the runtime stage has no licence label")
	}
	if !regexp.MustCompile(`(?m)^COPY LICENSE NOTICE /licenses/$`).MatchString(runtime) {
		out = append(out, "the runtime stage does not carry LICENSE and NOTICE")
	}
	if !strings.Contains(src, `go run ./internal/release/licences -goos "$TARGETOS" -goarch "$TARGETARCH" -out /out/licenses ./cmd/viafrei-api`+"\n") ||
		!regexp.MustCompile(`(?m)^COPY --from=build /out/licenses /licenses/third_party/$`).MatchString(runtime) {
		out = append(out, "the runtime stage does not carry the licences of what the binary links")
	}
	for _, line := range strings.Split(src, "\n") {
		f := strings.Fields(line)
		if len(f) > 1 && (f[0] == "ENV" || f[0] == "ARG") && secretWord.MatchString(line) {
			out = append(out, "a secret-like build value: "+line)
		}
	}
	return out
}

func TestDockerfileRules(t *testing.T) {
	req.Covers(t, "SSC-005", "SSC-017")
	src, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range dockerfileFindings(string(src)) {
		t.Error(f)
	}
}

func TestDockerfileRulesCanSayNo(t *testing.T) {
	req.Covers(t, "SSC-005", "SSC-017")
	good, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	// Each plant must produce the finding named for it, not just any finding.
	builder := regexp.MustCompile(`(golang:[0-9.a-z-]+)@sha256:[0-9a-f]{64}`)
	for want, bad := range map[string]string{
		"not pinned by digest: mirror.gcr.io/library/golang": builder.ReplaceAllString(string(good), "$1"),
		"does not run as nonroot":                            strings.Replace(string(good), "USER nonroot:nonroot", "USER root", 1),
		"secret-like build value":                            strings.Replace(string(good), "ENV VFAPI_SERVER_LISTEN_ADDR", "ENV VFAPI_DB_PASSWORD=x\nENV VFAPI_SERVER_LISTEN_ADDR", 1),
		"no /app healthcheck":                                regexp.MustCompile(`(?m)^HEALTHCHECK.*$`).ReplaceAllString(string(good), ""),
		"last stage must be runtime":                         string(good) + "\nFROM runtime AS debug\n",
		"no OCI source label":                                strings.Replace(string(good), "image.source=", "image.origin=", 1),
		"no licence label":                                   strings.Replace(string(good), `licenses="Apache-2.0"`, `licenses="MIT"`, 1),
		"not carry LICENSE and NOTICE":                       strings.Replace(string(good), "COPY LICENSE NOTICE", "COPY LICENSE", 1),
		"licences of what the binary links":                  strings.Replace(string(good), "-out /out/licenses ./cmd/viafrei-api\n", "-out /out/licenses ./cmd/viafrei-api || true\n", 1),
	} {
		if bad == string(good) {
			t.Fatalf("plant for %q changed nothing", want)
		}
		if got := strings.Join(dockerfileFindings(bad), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rules said %q", want, got)
		}
	}
}

func TestDockerignoreKeepsSecretsOut(t *testing.T) {
	req.Covers(t, "SSC-017")
	src, err := os.ReadFile(filepath.Join(root, ".dockerignore"))
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]bool{}
	for _, l := range strings.Split(string(src), "\n") {
		lines[strings.TrimSpace(l)] = true
	}
	for _, want := range []string{".git", ".env", ".env.*", "*.local.yaml", "testdata/fixtures"} {
		if !lines[want] {
			t.Errorf(".dockerignore does not exclude %s", want)
		}
	}
}

type composeFile struct {
	Services map[string]struct {
		Image       string            `yaml:"image"`
		Ports       []string          `yaml:"ports"`
		ReadOnly    bool              `yaml:"read_only"`
		CapDrop     []string          `yaml:"cap_drop"`
		Environment map[string]string `yaml:"environment"`
		Healthcheck map[string]any    `yaml:"healthcheck"`
		DependsOn   map[string]struct {
			Condition string `yaml:"condition"`
		} `yaml:"depends_on"`
		Networks []string `yaml:"networks"`
	} `yaml:"services"`
	Networks map[string]struct {
		Internal bool `yaml:"internal"`
	} `yaml:"networks"`
}

// composeFindings: the database is never published, the API only on a
// loopback address, both have healthchecks, the database is migrated by the
// release database.pin names (pinRef), which also seeds it after that, and
// the API waits for both to end well and for a healthy database, but not for
// answers of the sources that nothing states there, runs read-only without capabilities, and
// no secret is written into the file (every one is interpolated from .env).
func composeFindings(src []byte, pinRef string) []string {
	var c composeFile
	if err := yaml.Unmarshal(src, &c); err != nil {
		return []string{"compose.yaml does not parse: " + err.Error()}
	}
	db, okDB := c.Services["db"]
	api, okAPI := c.Services["api"]
	if !okDB || !okAPI {
		return []string{"compose.yaml needs the services db and api"}
	}
	var out []string
	if len(db.Ports) > 0 {
		out = append(out, "the database publishes a port")
	}
	// The public listener and the health listener (#92), each once, each on
	// the loopback default.
	if len(api.Ports) != 2 || !regexp.MustCompile(`^\$\{API_PUBLISH:-\[::1\]:8080\}:8080$`).MatchString(api.Ports[0]) ||
		!regexp.MustCompile(`^\$\{API_HEALTH_PUBLISH:-\[::1\]:8082\}:8082$`).MatchString(api.Ports[1]) {
		out = append(out, "the API must be published on the loopback defaults, its public listener then its health listener: "+strings.Join(api.Ports, ", "))
	}
	if db.Healthcheck == nil || api.Healthcheck == nil {
		out = append(out, "a service has no healthcheck")
	}
	if api.DependsOn["db"].Condition != "service_healthy" {
		out = append(out, "the API does not wait for a healthy database")
	}
	for _, svc := range []string{"db-migrate", "db-seed"} {
		if c.Services[svc].Image != pinRef {
			out = append(out, svc+" does not run the release database.pin names, "+pinRef)
		}
	}
	if c.Services["db-seed"].DependsOn["db-migrate"].Condition != "service_completed_successfully" {
		out = append(out, "the fixtures are seeded before the database is migrated")
	}
	if api.DependsOn["db-seed"].Condition != "service_completed_successfully" {
		out = append(out, "the API does not wait for the database to be migrated and seeded")
	}
	if api.Environment["VFAPI_HEALTH_ANSWERS_WAIT"] != "0s" {
		out = append(out, "the API waits for the sources' answers, which nothing in the stack states")
	}
	if !api.ReadOnly || len(api.CapDrop) != 1 || api.CapDrop[0] != "ALL" {
		out = append(out, "the API must run read-only with every capability dropped")
	}
	for _, n := range db.Networks {
		if !c.Networks[n].Internal {
			out = append(out, "the database is on a non-internal network: "+n)
		}
	}
	for svc, s := range map[string]map[string]string{"db": db.Environment, "api": api.Environment} {
		for k, v := range s {
			if secretWord.MatchString(k) && !strings.HasPrefix(v, "${") {
				out = append(out, svc+": "+k+" is written into compose.yaml")
			}
			if strings.Contains(v, ":") && strings.Contains(v, "@") && !strings.Contains(v, "${") {
				out = append(out, svc+": "+k+" holds a literal credential")
			}
		}
	}
	return out
}

func readPin(t *testing.T) pgtest.Pin {
	t.Helper()
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := pgtest.ReadPin(abs)
	if err != nil {
		t.Fatal(err)
	}
	return pin
}

func TestComposeRules(t *testing.T) {
	req.Covers(t, "SSC-017", "SSC-019")
	src, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range composeFindings(src, readPin(t).Ref) {
		t.Error(f)
	}
}

func TestComposeRulesCanSayNo(t *testing.T) {
	req.Covers(t, "SSC-017", "SSC-019")
	good, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pin := readPin(t)
	// Each plant must produce the finding named for it, not just any finding.
	for want, edit := range map[string][2]string{
		"db-migrate does not run the release":    {"  db-migrate:\n    image: " + pin.Ref, "  db-migrate:\n    image: other/database:9.9.9"},
		"db-seed does not run the release":       {"  db-seed:\n    image: " + pin.Ref, "  db-seed:\n    image: other/database:9.9.9"},
		"seeded before the database is migrated": {"      db-migrate:\n        condition: service_completed_successfully", "      db-migrate:\n        condition: service_started"},
		"wait for the database to be migrated":   {"      db-seed:\n        condition: service_completed_successfully", "      db-seed:\n        condition: service_started"},
		"database publishes a port":              {"    networks: [backend]\n\n  # The platform's schema", "    networks: [backend]\n    ports: [\"5432:5432\"]\n\n  # The platform's schema"},
		"on the loopback defaults":               {`"${API_PUBLISH:-[::1]:8080}:8080"`, `"8080:8080"`},
		"its health listener":                    {`"${API_HEALTH_PUBLISH:-[::1]:8082}:8082"`, `"8082:8082"`},
		"waits for the sources' answers":         {"VFAPI_HEALTH_ANSWERS_WAIT: 0s", "VFAPI_HEALTH_ANSWERS_WAIT: 30m"},
		"does not wait for a healthy":            {"      db:\n        condition: service_healthy\n      db-seed:", "      db:\n        condition: service_started\n      db-seed:"},
		"written into compose.yaml":              {"POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}", "POSTGRES_PASSWORD: hunter2"},
		"read-only with every capability":        {"read_only: true\n    cap_drop: [ALL]\n    security_opt: [\"no-new-privileges:true\"]\n    # Design", "read_only: false\n    cap_drop: [ALL]\n    security_opt: [\"no-new-privileges:true\"]\n    # Design"},
		"non-internal network":                   {"    internal: true\n", ""},
	} {
		bad := strings.Replace(string(good), edit[0], edit[1], 1)
		if bad == string(good) {
			t.Fatalf("plant for %q did not change the file", want)
		}
		if got := strings.Join(composeFindings([]byte(bad), pin.Ref), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rules said %q", want, got)
		}
	}
}

// TestEnvExampleHoldsPlaceholdersOnly: every value in .env.example is a
// placeholder, and .env itself is ignored by git.
func TestEnvExampleHoldsPlaceholdersOnly(t *testing.T) {
	req.Covers(t, "SSC-017")
	src, err := os.ReadFile(filepath.Join(root, ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, l := range strings.Split(string(src), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		read++
		if secretWord.MatchString(k) && !strings.HasPrefix(v, "change-me") {
			t.Errorf(".env.example sets %s to a value that is not a change-me placeholder", k)
		}
	}
	if read == 0 {
		t.Fatal("no variable read from .env.example")
	}
	ignore, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\.env$`).Match(ignore) {
		t.Error(".gitignore does not ignore .env")
	}
}
