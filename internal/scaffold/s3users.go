package scaffold

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// S3ConfigPath is the s3 service's users file, relative to the project
// root. compose.yml mounts it at s3ConfigInContainer.
const S3ConfigPath = "seaweedfs/s3.json"

const s3ConfigInContainer = "/etc/seaweedfs/s3.json"

// S3Config gives SeaweedFS two users. neptuno, with the keys repos and S3
// Manager use, is an admin: SeaweedFS lists buckets only to a user it
// knows, and shows an admin every bucket. anonymous lets unsigned requests,
// such as the rails entrypoint's curl that creates its bucket, keep doing
// anything, as they could before SeaweedFS had users. Other keys are
// refused.
const S3Config = `{
  "identities": [
    {
      "name": "neptuno",
      "credentials": [{"accessKey": "neptuno", "secretKey": "neptuno"}],
      "actions": ["Admin", "Read", "Write", "List", "Tagging"]
    },
    {
      "name": "anonymous",
      "actions": ["Admin", "Read", "Write", "List", "Tagging"]
    }
  ]
}
`

// s3Command is the s3 service's command, reading its users from S3Config.
const s3Command = "server -s3 -s3.config=" + s3ConfigInContainer + " -dir=/data"

// s3ConfigMount mounts S3ConfigPath into the s3 container.
const s3ConfigMount = "./" + S3ConfigPath + ":" + s3ConfigInContainer + ":ro"

// The s3 service's command and volumes lines as projects made before
// S3Config have them.
var (
	oldS3Command = regexp.MustCompile(`(?m)^([ \t]+)command: server -s3 -dir=/data[ \t]*$`)
	oldS3Volumes = regexp.MustCompile(`(?m)^([ \t]+)volumes: \["s3:/data"\][ \t]*$`)
)

// S3UsersNeeded reports whether the project at root has the s3 service
// without S3Config's users, so SeaweedFS lists no buckets. UpgradeS3Users
// fixes that.
func S3UsersNeeded(root string) bool {
	plan, err := planS3Users(root)
	return err == nil && (plan.compose != nil || plan.config)
}

// UpgradeS3Users gives a project's s3 service S3Config's users: it writes
// S3ConfigPath when it is missing, and points compose.yml's s3 command at
// it and mounts it, when the service is as Neptuno wrote it. A service
// changed by hand gets a note saying what to change instead. It returns
// what it did, one line per change.
func UpgradeS3Users(root string) ([]string, error) {
	plan, err := planS3Users(root)
	if err != nil {
		return nil, err
	}
	var log []string
	if plan.config {
		path := filepath.Join(root, filepath.FromSlash(S3ConfigPath))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return log, err
		}
		if err := os.WriteFile(path, []byte(S3Config), 0o644); err != nil {
			return log, err
		}
		log = append(log, "created "+S3ConfigPath)
	}
	if plan.compose != nil {
		if err := os.WriteFile(filepath.Join(root, "compose.yml"), plan.compose, 0o644); err != nil {
			return log, err
		}
		log = append(log, "updated compose.yml service s3: reads its users from "+S3ConfigPath)
	}
	return append(log, plan.notes...), nil
}

type s3UsersPlan struct {
	// compose is compose.yml with the s3 service reading S3Config.
	compose []byte
	// config says S3ConfigPath needs writing.
	config bool
	notes  []string
}

func planS3Users(root string) (s3UsersPlan, error) {
	var plan s3UsersPlan
	src, err := os.ReadFile(filepath.Join(root, "compose.yml"))
	if errors.Is(err, fs.ErrNotExist) {
		return plan, nil
	}
	if err != nil {
		return plan, err
	}
	var cf struct {
		Services map[string]struct {
			Command any `yaml:"command"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(src, &cf); err != nil {
		return plan, fmt.Errorf("compose.yml: %w", err)
	}
	s3, ok := cf.Services["s3"]
	if !ok {
		return plan, nil
	}
	command, _ := s3.Command.(string)
	switch {
	case strings.Contains(command, s3ConfigInContainer):
		// Already reads S3Config: it only needs the file, if it's gone.
	case strings.Contains(command, "-s3.config"):
		// Users of its own: leave them be.
		return plan, nil
	case command == "server -s3 -dir=/data" && len(oldS3Command.FindAll(src, -1)) == 1 && len(oldS3Volumes.FindAll(src, -1)) == 1:
		out := oldS3Command.ReplaceAll(src, []byte("${1}command: "+s3Command))
		out = oldS3Volumes.ReplaceAll(out, []byte(`${1}volumes: ["s3:/data", "`+s3ConfigMount+`"]`))
		plan.compose = out
	default:
		plan.notes = append(plan.notes, fmt.Sprintf("note    compose.yml's s3 service has a command or volumes of its own, so SeaweedFS lists no buckets; give it `command: %s` and mount %s at %s", s3Command, S3ConfigPath, s3ConfigInContainer))
		return plan, nil
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(S3ConfigPath))); errors.Is(err, fs.ErrNotExist) {
		plan.config = true
	}
	return plan, nil
}
