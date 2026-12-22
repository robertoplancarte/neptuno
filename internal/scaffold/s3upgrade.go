package scaffold

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// OldS3Endpoint is where projects made before S3Host reached the s3
// service. Presigned URLs signed for it only open inside the containers.
const OldS3Endpoint = "http://s3:8333"

// oldS3EntrypointBlock is the bucket setup the rails stack's entrypoint.sh
// had before S3Host. It sent curl to $AWS_ENDPOINT, which curl can't reach
// once that is http://s3.localhost.
const oldS3EntrypointBlock = `# The storage_s3 option keeps uploads in this bucket on SeaweedFS. It is
# created in the background, as SeaweedFS can take a while to start. 409 means
# it already exists, as on every start after the first.
if [ -n "$S3_BUCKET" ] && [ -n "$AWS_ENDPOINT" ]; then
  (
    for _ in $(seq 1 120); do
      status=$(curl -s -o /dev/null -w '%{http_code}' -X PUT "$AWS_ENDPOINT/$S3_BUCKET")
      case "$status" in 200 | 409) exit 0 ;; esac
      sleep 2
    done
    echo "entrypoint.sh: could not create bucket $S3_BUCKET at $AWS_ENDPOINT (last HTTP status: $status)" >&2
  ) &
fi
`

// S3EntrypointBlock is the bucket setup UpgradeS3 puts in place of
// oldS3EntrypointBlock. The rails stack's entrypoint.sh has the same, which
// a test checks.
const S3EntrypointBlock = `# The storage_s3 option keeps uploads in this bucket on SeaweedFS, at
# AWS_ENDPOINT, http://s3.localhost: the proxy, by the name browsers use too.
# It is created in the background, as SeaweedFS can take a while to start. 409
# means it already exists, as on every start after the first. curl takes every
# *.localhost name to 127.0.0.1 without asking DNS, so s3_curl hands it the
# address the name has in this container (Ruby and the AWS SDKs ask DNS).
if [ -n "$S3_BUCKET" ] && [ -n "$AWS_ENDPOINT" ]; then
  (
    s3_host=${AWS_ENDPOINT#*://} && s3_host=${s3_host%%/*}
    case "$s3_host" in
    *:*) s3_port=${s3_host##*:} s3_host=${s3_host%:*} ;;
    *) case "$AWS_ENDPOINT" in https:*) s3_port=443 ;; *) s3_port=80 ;; esac ;;
    esac
    s3_curl() {
      s3_ip=$(getent hosts "$s3_host" | awk 'NR == 1 { print $1 }')
      curl -s ${s3_ip:+--resolve "$s3_host:$s3_port:$s3_ip"} "$@"
    }
    for _ in $(seq 1 120); do
      status=$(s3_curl -o /dev/null -w '%{http_code}' -X PUT "$AWS_ENDPOINT/$S3_BUCKET")
      case "$status" in 200 | 409) break ;; esac
      sleep 2
    done
    case "$status" in 200 | 409) ;; *)
      echo "entrypoint.sh: could not create bucket $S3_BUCKET at $AWS_ENDPOINT (last HTTP status: $status)" >&2
      exit 1
      ;;
    esac
    # Pages on S3_CORS_ORIGINS, a comma-separated list, may upload straight to
    # the bucket (Active Storage direct uploads, presigned PUTs), as in
    # production. It is set once: rules the bucket has are left alone.
    [ -n "$S3_CORS_ORIGINS" ] || exit 0
    [ "$(s3_curl -o /dev/null -w '%{http_code}' "$AWS_ENDPOINT/$S3_BUCKET?cors")" = 404 ] || exit 0
    origins=$(printf '%s\n' "$S3_CORS_ORIGINS" | tr ',' '\n' |
      sed -n 's|^ *\([^ ][^ ]*\) *$|<AllowedOrigin>\1</AllowedOrigin>|p' | tr -d '\n')
    s3_curl -f -o /dev/null -X PUT "$AWS_ENDPOINT/$S3_BUCKET?cors" --data-binary "<CORSConfiguration><CORSRule>$origins<AllowedMethod>GET</AllowedMethod><AllowedMethod>HEAD</AllowedMethod><AllowedMethod>PUT</AllowedMethod><AllowedMethod>POST</AllowedMethod><AllowedHeader>*</AllowedHeader><ExposeHeader>ETag</ExposeHeader><MaxAgeSeconds>3600</MaxAgeSeconds></CORSRule></CORSConfiguration>" ||
      echo "entrypoint.sh: could not set the CORS rules of bucket $S3_BUCKET" >&2
  ) &
fi
`

// oldS3Value matches an env line whose value is OldS3Endpoint, quoted or
// not, with or without a final slash.
var oldS3Value = regexp.MustCompile(`(?m)^(\s*(?:export\s+)?[A-Za-z_][A-Za-z0-9_]*=)(["']?)http://s3:8333/?(["']?)[ \t]*$`)

// S3UpgradeNeeded reports whether the project at root has the s3 service
// but still reaches it the way projects made before S3Host did: its proxy
// lacks the S3Host alias, or an env file or a rails entrypoint.sh still
// uses OldS3Endpoint. UpgradeS3 fixes that.
func S3UpgradeNeeded(root string) bool {
	plan, err := planS3Upgrade(root)
	return err == nil && plan.needed()
}

// UpgradeS3 moves a project made before S3Host to it: it gives compose.yml's
// proxy the S3Host network alias, points env values of OldS3Endpoint at
// S3Endpoint, and replaces the bucket setup in rails repos' entrypoint.sh
// files, whose curl can't reach S3Host. Personal *.local.env files and
// anything it doesn't recognise are left alone, with a note saying what to
// change by hand. It does nothing to a project without the s3 service, and
// returns what it did, one line per change.
func UpgradeS3(root string) ([]string, error) {
	plan, err := planS3Upgrade(root)
	if err != nil || !plan.needed() {
		return plan.notes, err
	}
	var log []string
	if plan.compose != nil {
		if err := os.WriteFile(filepath.Join(root, "compose.yml"), plan.compose, 0o644); err != nil {
			return log, err
		}
		log = append(log, "added   compose.yml proxy network alias "+S3Host)
	}
	for _, f := range plan.files {
		if err := os.WriteFile(filepath.Join(root, f.path), f.content, 0o644); err != nil {
			return log, err
		}
		log = append(log, "updated "+filepath.ToSlash(f.path)+": "+f.what)
	}
	log = append(log, plan.notes...)
	return log, nil
}

type s3Plan struct {
	// compose is compose.yml with the alias, when it needs it.
	compose []byte
	files   []s3File
	notes   []string
}

type s3File struct {
	path, what string
	content    []byte
}

func (p s3Plan) needed() bool { return p.compose != nil || len(p.files) > 0 }

func planS3Upgrade(root string) (s3Plan, error) {
	var plan s3Plan
	src, err := os.ReadFile(filepath.Join(root, "compose.yml"))
	if errors.Is(err, fs.ErrNotExist) {
		return plan, nil
	}
	if err != nil {
		return plan, err
	}
	var cf struct {
		Services map[string]struct {
			Networks any `yaml:"networks"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(src, &cf); err != nil {
		return plan, fmt.Errorf("compose.yml: %w", err)
	}
	if _, ok := cf.Services["s3"]; !ok {
		return plan, nil
	}
	if proxy, ok := cf.Services["proxy"]; ok && !hasS3Alias(proxy.Networks) {
		if proxy.Networks != nil {
			plan.notes = append(plan.notes, "note    compose.yml's proxy has networks of its own; add "+S3Host+" to its default network's aliases by hand")
		} else if out, err := addProxyAlias(src); err != nil {
			plan.notes = append(plan.notes, "note    "+err.Error())
		} else {
			plan.compose = out
		}
	}

	envDir := filepath.Join(root, "environments")
	err = filepath.WalkDir(envDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".env") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil || !oldS3Value.Match(b) {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if strings.HasSuffix(d.Name(), ".local.env") {
			plan.notes = append(plan.notes, "note    "+filepath.ToSlash(rel)+" sets "+OldS3Endpoint+"; change it to "+S3Endpoint)
			return nil
		}
		plan.files = append(plan.files, s3File{rel, OldS3Endpoint + " is now " + S3Endpoint,
			oldS3Value.ReplaceAll(b, []byte("${1}${2}"+S3Endpoint+"${3}"))})
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return plan, err
	}

	entrypoints, _ := filepath.Glob(filepath.Join(root, "dockerfiles", "*", "entrypoint.sh"))
	slices.Sort(entrypoints)
	for _, path := range entrypoints {
		b, err := os.ReadFile(path)
		if err != nil {
			return plan, err
		}
		rel, _ := filepath.Rel(root, path)
		text := strings.ReplaceAll(string(b), "\r\n", "\n")
		switch {
		case strings.Contains(text, oldS3EntrypointBlock):
			plan.files = append(plan.files, s3File{rel, "the bucket setup reaches " + S3Host,
				[]byte(strings.Replace(text, oldS3EntrypointBlock, S3EntrypointBlock, 1))})
		case strings.Contains(text, `curl -s -o /dev/null -w '%{http_code}' -X PUT "$AWS_ENDPOINT/$S3_BUCKET"`):
			plan.notes = append(plan.notes, "note    "+filepath.ToSlash(rel)+" creates its bucket with curl, which can't reach "+S3Host+"; see Object storage in docs/projects.md in Neptuno's repo")
		}
	}
	return plan, nil
}

// hasS3Alias reports whether a service's networks give it S3Host on the
// default network.
func hasS3Alias(networks any) bool {
	m, ok := networks.(map[string]any)
	if !ok {
		return false
	}
	def, ok := m["default"].(map[string]any)
	if !ok {
		return false
	}
	aliases, _ := def["aliases"].([]any)
	return slices.Contains(aliases, any(S3Host))
}

// addProxyAlias appends ProxyAliases to the proxy service in a compose
// file that has none, keeping everything else byte for byte.
func addProxyAlias(src []byte) ([]byte, error) {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	indentOf := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

	services := slices.IndexFunc(lines, func(l string) bool { return servicesKey.MatchString(l) })
	if services < 0 {
		return nil, errors.New("could not find services: in compose.yml; give the proxy the " + S3Host + " alias by hand")
	}
	start, svcIndent := -1, -1
	for i := services + 1; i < len(lines); i++ {
		l := lines[i]
		if isBlankOrComment(l) {
			continue
		}
		n := indentOf(l)
		if n == 0 {
			break
		}
		if svcIndent < 0 {
			svcIndent = n
		}
		if n == svcIndent && proxyKey.MatchString(strings.TrimLeft(l, " ")) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, errors.New("could not find the proxy service in compose.yml; give it the " + S3Host + " alias by hand")
	}
	end, propIndent := len(lines), -1
	for i := start + 1; i < len(lines); i++ {
		if isBlankOrComment(lines[i]) {
			continue
		}
		n := indentOf(lines[i])
		if n <= svcIndent {
			end = i
			break
		}
		if propIndent < 0 {
			propIndent = n
		}
	}
	if propIndent < 0 {
		return nil, errors.New("compose.yml's proxy service is empty; give it the " + S3Host + " alias by hand")
	}
	at := end
	for at > start+1 && isBlankOrComment(lines[at-1]) {
		at--
	}
	step := propIndent - svcIndent
	var add []string
	for _, l := range strings.Split(strings.TrimRight(ProxyAliases, "\n"), "\n") {
		t := strings.TrimLeft(l, " ")
		add = append(add, strings.Repeat(" ", propIndent+(len(l)-len(t))/2*step)+t)
	}
	out := append(append(slices.Clone(lines[:at]), add...), lines[at:]...)
	result := []byte(strings.Join(out, "\n") + "\n")

	var check struct {
		Services map[string]struct {
			Networks any `yaml:"networks"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(result, &check); err != nil || !hasS3Alias(check.Services["proxy"].Networks) {
		return nil, errors.New("could not add the " + S3Host + " alias to compose.yml's proxy; add it by hand")
	}
	return result, nil
}

var (
	servicesKey = regexp.MustCompile(`^services:\s*(#.*)?$`)
	proxyKey    = regexp.MustCompile(`^["']?proxy["']?:\s*(#.*)?$`)
)

func isBlankOrComment(l string) bool {
	t := strings.TrimSpace(l)
	return t == "" || strings.HasPrefix(t, "#")
}
