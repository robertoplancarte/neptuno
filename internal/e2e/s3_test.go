// Package e2e holds tests that start real containers. They pull images and
// publish port 80, so they only run with NEPTUNO_E2E=1:
//
//	NEPTUNO_E2E=1 go test ./internal/e2e/
//
// NEPTUNO_ENGINE=podman (and NEPTUNO_COMPOSE) run them with Podman.
package e2e

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robertoplancarte/neptuno/internal/engine"
	"github.com/robertoplancarte/neptuno/internal/scaffold"
)

func requireE2E(t *testing.T) engine.Engine {
	t.Helper()
	if os.Getenv("NEPTUNO_E2E") != "1" {
		t.Skip("starts containers; set NEPTUNO_E2E=1 to run")
	}
	e := engine.Current()
	for _, p := range e.Programs() {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s not installed", p)
		}
	}
	return e
}

// run runs a docker command line with the engine and returns its stdout.
func run(t *testing.T, e engine.Engine, dir, stdin string, argv ...string) (string, error) {
	t.Helper()
	argv = e.Argv(argv)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s: %v\n%s%s", strings.Join(argv, " "), err, out.String(), errOut.String())
	}
	return out.String(), nil
}

// TestPresignedURLsOpenFromHostAndContainers checks that a presigned URL an
// S3 SDK signs in a repo's container, for S3_ENDPOINT, opens there and on
// this machine, as a browser would open it.
func TestPresignedURLsOpenFromHostAndContainers(t *testing.T) {
	e := requireE2E(t)
	name := fmt.Sprintf("neptunoe2e%d", time.Now().UnixNano()%1_000_000)
	dir := filepath.Join(t.TempDir(), name)
	if _, err := scaffold.Init(scaffold.Options{Name: name, Dir: dir, Services: []string{"s3"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { run(t, e, dir, "", "docker", "compose", "down", "-v", "--remove-orphans") })
	if _, err := run(t, e, dir, "", "docker", "compose", "up", "-d", "proxy", "s3"); err != nil {
		t.Fatal(err)
	}
	network := name + "_default"
	endpoint := scaffold.S3Endpoint

	// A repo's container: the AWS CLI, which resolves names the way Ruby,
	// Node and the SDKs do, with path-style addressing.
	aws := func(stdin, script string) (string, error) {
		return run(t, e, dir, stdin, "docker", "run", "--rm", "-i", "--network", network,
			"-e", "AWS_ACCESS_KEY_ID=neptuno", "-e", "AWS_SECRET_ACCESS_KEY=neptuno", "-e", "AWS_DEFAULT_REGION=us-east-1",
			"--entrypoint", "sh", "amazon/aws-cli", "-c",
			"aws configure set default.s3.addressing_style path && "+script)
	}
	var err error
	for i := 0; i < 60; i++ { // SeaweedFS takes a while to start
		if _, err = aws("", "aws --endpoint-url "+endpoint+" s3api create-bucket --bucket e2e"); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		t.Fatalf("creating the bucket through %s: %v", endpoint, err)
	}
	// SeaweedFS lists buckets only to a user it knows, which S3Config makes
	// the neptuno keys; S3 Manager's front page is this list.
	if got, err := aws("", "aws --endpoint-url "+endpoint+" s3api list-buckets --query 'Buckets[].Name' --output text"); err != nil || !strings.Contains(got, "e2e") {
		t.Errorf("list-buckets = %q, %v; want the e2e bucket", got, err)
	}
	if _, err := aws("hello from neptuno", "aws --endpoint-url "+endpoint+" s3 cp - s3://e2e/hello.txt"); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got, err := aws("", "aws --endpoint-url "+endpoint+" s3 cp s3://e2e/hello.txt -"); err != nil || got != "hello from neptuno" {
		t.Fatalf("download = %q, %v", got, err)
	}
	url, err := aws("", "aws --endpoint-url "+endpoint+" s3 presign s3://e2e/hello.txt")
	url = strings.TrimSpace(url)
	if err != nil || !strings.HasPrefix(url, endpoint+"/e2e/hello.txt?") || !strings.Contains(url, "X-Amz-Signature=") {
		t.Fatalf("presign = %q, %v", url, err)
	}

	// From another container, with the system resolver (not curl, which
	// takes every *.localhost name to 127.0.0.1).
	got, err := run(t, e, dir, "", "docker", "run", "--rm", "--network", network, "python:3.12-slim",
		"python3", "-c", "import sys, urllib.request; sys.stdout.write(urllib.request.urlopen(sys.argv[1]).read().decode())", url)
	if err != nil || got != "hello from neptuno" {
		t.Errorf("presigned GET in a container = %q, %v", got, err)
	}

	// From this machine, as a browser does: s3.localhost is 127.0.0.1:80,
	// where the proxy listens.
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:80")
	}}}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("presigned GET on this machine: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "hello from neptuno" {
		t.Errorf("presigned GET on this machine = %d %q", resp.StatusCode, body)
	}
}
