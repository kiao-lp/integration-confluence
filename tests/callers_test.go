package runnerhttp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kiao/worker/internal/core/access"
	"kiao/worker/internal/core/containerexec"
	"kiao/worker/internal/core/httpbroker"
	"kiao/worker/internal/hybridflow-runner/boards"
	"kiao/worker/internal/hybridflow-runner/playback"
	"kiao/worker/internal/hybridflow-runner/turns"
	"kiao/worker/internal/hybridflow-runner/turns/events"
)

func TestLotAIsolatedCallers(t *testing.T) {
	dir, image := os.Getenv("KIAO_A_PACKAGE"), os.Getenv("KIAO_TEST_BROKER_IMAGE")
	if dir == "" || image == "" {
		t.Fatal("le dépôt candidat et l’image de recette M3 sont requis")
	}
	read := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var envelope struct {
		Operation string
		Resource  map[string]any
	}
	if err := json.Unmarshal(read("examples/autorise.json"), &envelope); err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Authentication struct{ Scheme, Mode, ConnectionType string }
		Cases          map[string]struct {
			Request struct {
				Method, Path string
				Query        map[string]any
			}
			Provider, Expected json.RawMessage
			Status             int
		}
	}
	if err := json.Unmarshal(read("tests/recette.json"), &spec); err != nil {
		t.Fatal(err)
	}
	scenario := spec.Cases[envelope.Operation]
	const secret = "isolated-lot-a-credential-witness"
	var received atomic.Int32
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		user, password, basic := r.BasicAuth()
		auth := spec.Authentication.Mode == "basic" && basic && user == "recipe-owner" && password == secret ||
			spec.Authentication.Mode == "bearer" && r.Header.Get("Authorization") == "Bearer "+secret
		query := r.URL.Query()
		matches := len(query) == len(scenario.Request.Query)
		for k, v := range scenario.Request.Query {
			matches = matches && len(query[k]) == 1 && query.Get(k) == fmt.Sprint(v)
		}
		if !auth || !matches || r.Method != scenario.Request.Method || r.URL.Path != scenario.Request.Path {
			t.Error("requête fournisseur inattendue")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", secret)
		w.WriteHeader(scenario.Status)
		w.Write(scenario.Provider)
	}))
	defer service.Close()

	profile := containerexec.Profile{ID: "lot-a", Image: image, TurnTimeoutSeconds: 45,
		Mounts: []containerexec.Mount{{Source: "/out", Target: "/workspace/out", Access: "rw"}}}
	rt := dockerScript(t, profile)
	executor, store := rt.cfg.Containers, rt.cfg.Credentials
	registry, err := httpbroker.OpenRegistry(store.Location())
	if err != nil {
		t.Fatal(err)
	}
	executor.HTTPBroker = &httpbroker.Broker{Registry: registry, Store: store, Transport: service.Client().Transport, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	commit, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := registry.Import(dir, strings.TrimSpace(string(commit)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Approve(receipt.Revision); err != nil {
		t.Fatal(err)
	}
	connection := httpbroker.Connection{BaseURL: service.URL, Type: spec.Authentication.ConnectionType, AuthScheme: spec.Authentication.Scheme, Mode: spec.Authentication.Mode, Secret: secret}
	if connection.Mode == "basic" {
		connection.User = "recipe-owner"
	}
	raw, _ := json.Marshal(connection)
	if err := httpbroker.ConfigureConnection(store, "lot-a-recette", bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	profile.HTTPGrants = []httpbroker.Grant{{Approval: receipt.Revision, OperationID: envelope.Operation, Resource: envelope.Resource, Connection: "lot-a-recette"}}
	out := filepath.Join(rt.root, "out")
	for _, path := range []string{"scripts/appel.sh", "examples/autorise.json", "examples/hors-perimetre.json"} {
		dest := filepath.Join(out, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, read(path), 0644); err != nil {
			t.Fatal(err)
		}
	}
	probe := `set -eu
test -S "$KIAO_CHANNEL_SOCKET"
test -z "${KIAO_CREDENTIALS_PATH:-}"
test "$(id -u)" -ne 0
test -z "$(tail -n +2 /proc/net/route)"
sh scripts/appel.sh < examples/autorise.json > "ok-$1"
rc=0
sh scripts/appel.sh < examples/hors-perimetre.json > "refus-$1" || rc=$?
test "$rc" -eq 22
cat "ok-$1"
`
	if err := os.WriteFile(filepath.Join(out, "probe"), []byte(probe), 0644); err != nil {
		t.Fatal(err)
	}
	assert := func(t *testing.T, caller string, wantCalls int32) {
		t.Helper()
		for path, expected := range map[string][]byte{"ok-" + caller: scenario.Expected, "refus-" + caller: []byte(`{"code":"access_denied","status":403}`)} {
			actual, err := os.ReadFile(filepath.Join(out, path))
			var got, want any
			if err != nil || json.Unmarshal(actual, &got) != nil || json.Unmarshal(expected, &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("sortie %s inattendue: %s (%v)", path, actual, err)
			}
		}
		if n := received.Load(); n != wantCalls {
			t.Fatalf("envois fournisseur=%s", strconv.Itoa(int(n)))
		}
	}
	saveContainerProfile(t, rt, profile)
	rt.editFlowNode("script", func(n *boards.FlowNode) {
		n.WorkingFolder, n.ContainerProfile = "/out", profile.ID
		n.Script = "/bin/sh ./probe script"
	})
	rt.play("script")
	rt.waitIdle()
	logs := scriptRunLogs(t, rt)
	if len(logs) != 1 || logs[0].ExitCode == nil || *logs[0].ExitCode != 0 || strings.Contains(logs[0].Stdout+logs[0].Stderr, secret) {
		t.Fatalf("System Script en échec: %+v", logs)
	}
	assert(t, "script", 1)

	executor.Transports[containerexec.ResponsesTransport] = &fixtureResponses{command: "/bin/sh ./probe codex", shellOnly: true}
	profile.ID = "lot-a-ai"
	profile.Channels = []containerexec.Grant{{Operation: containerexec.Operation{Transport: containerexec.ResponsesTransport,
		Destination: "https://api.openai.com", Resource: "/v1/responses", Method: "POST"}, Credential: containerexec.ResponsesCredential}}
	saveContainerProfile(t, rt, profile)
	card := boards.FlowNode{ID: "review", Type: "ai", ContainerProfile: profile.ID, Settings: boards.FlowNodeSettings{Folder: "/out", Permission: "bypassPermissions", Effort: "low"}}
	run := &playback.ChainRun{Id: "lot-a-test", Handle: "review", Owner: access.AnonymousIdentity}
	id, err := rt.runner.ConversationFor(run, card, playback.PlayAgent{Harness: "codex", Model: "local"}, "codex")
	if err != nil {
		t.Fatal(err)
	}
	cleanAgentVolume(t, "codex", id)
	viewer := events.NewClient(codexTestConnection{}, "owner")
	t.Cleanup(func() { rt.hub.Subscriptions.UnsubscribeAll(viewer); viewer.Close() })
	rt.hub.HandlePrompt(viewer, access.AnonymousIdentity, turns.Command{ConversationID: id, Prompt: "Use the candidate broker skill."})
	job := rt.hub.GetJob(id)
	if job == nil {
		t.Fatal("exécution AI refusée")
	}
	select {
	case <-job.Settled:
	case <-time.After(time.Minute):
		rt.hub.StopProcess(id, "test")
		t.Fatal("délai AI dépassé")
	}
	metadata, err := rt.convs.Get(id)
	if err != nil || metadata.LastExitCode == nil || *metadata.LastExitCode != 0 {
		t.Fatalf("AI en échec : %s", job.LastFailure())
	}
	records, _ := rt.convs.Messages(id)
	transcript, _ := json.Marshal(records)
	if bytes.Contains(transcript, []byte(secret)) {
		t.Fatal("secret dans la transcription")
	}
	assert(t, "codex", 2)
}
