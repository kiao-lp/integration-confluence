package httpbroker

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type r2Reply struct {
	Status  int               `json:"status"`
	JSON    json.RawMessage   `json:"json,omitempty"`
	Bytes   string            `json:"bytes,omitempty"`
	Media   string            `json:"media,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

type r2Step struct {
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Query     map[string]any    `json:"query,omitempty"`
	Body      json.RawMessage   `json:"body,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Multipart map[string]string `json:"multipart,omitempty"`
	Response  r2Reply           `json:"response"`
}

type r2Call struct {
	Operation     string         `json:"operation"`
	Resource      map[string]any `json:"resource,omitempty"`
	Parameters    map[string]any `json:"parameters"`
	Status        int            `json:"status"`
	Expected      json.RawMessage
	ExpectedBytes string
	AcceptHandle  bool
}

type r2Negative struct {
	Provider   []r2Step
	Parameters map[string]any
	Status     int
	Mutations  int
}

type r2Case struct {
	r2Call
	Scenario, LegacyResult string
	Provider, Legacy       []r2Step
	ReadbackJSON           json.RawMessage `json:"readback"`
	Mutations              int
	Negative               []r2Negative
	Grant                  struct {
		RedirectTargets []RedirectTarget
	}
	Client                  map[string]any
	Calls, ExtraGrants      []r2Call
	LegacyAcceptsUnverified bool
}

type r2Spec struct {
	Cases         map[string][]r2Case
	Prerequisites []string
}

type r2Witness struct {
	t               *testing.T
	mu              sync.Mutex
	base, mode      string
	legacy          bool
	work, state     []r2Step
	cursor, changed int
	requiredWrites  int
}

func r2Decode(t *testing.T, encoded string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (w *r2Witness) configure(work, state []r2Step, requiredWrites int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.work, w.state, w.cursor, w.changed, w.requiredWrites = work, state, 0, 0, requiredWrites
}

func (w *r2Witness) counts(t *testing.T, requests, mutations int) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cursor != requests || w.changed != mutations {
		t.Fatalf("requêtes %d/%d, mutations %d/%d", w.cursor, requests, w.changed, mutations)
	}
}

func (w *r2Witness) ServeHTTP(resp http.ResponseWriter, req *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	i := w.cursor
	w.cursor++
	var expected r2Step
	switch {
	case i < len(w.work):
		expected = w.work[i]
	case i-len(w.work) < len(w.state) && w.changed == w.requiredWrites:
		expected = w.state[i-len(w.work)]
	default:
		w.t.Errorf("requête inattendue n°%d %s %s", i+1, req.Method, req.URL.Path)
		resp.WriteHeader(http.StatusBadRequest)
		return
	}
	query := wireRequest{Query: expected.Query}
	user, pw, basic := req.BasicAuth()
	auth := w.mode == "basic" && basic && user == "recipe-owner" && pw == recipeCredential ||
		w.mode == "bearer" && req.Header.Get("Authorization") == "Bearer "+recipeCredential
	if header, ok := expected.Headers["Authorization"]; ok {
		auth = req.Header.Get("Authorization") == header
	}
	if !auth || expected.Method != req.Method || expected.Path != req.URL.Path || query.query().Encode() != req.URL.Query().Encode() {
		w.t.Errorf("requête %d: reçu %s %s?%s, attendu %s %s?%s (auth=%v)", i+1, req.Method, req.URL.Path, req.URL.RawQuery, expected.Method, expected.Path, query.query().Encode(), auth)
		resp.WriteHeader(http.StatusBadRequest)
		return
	}
	for name, value := range expected.Headers {
		if req.Header.Get(name) != value {
			w.t.Errorf("en-tête %s inattendu", name)
			resp.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	if expected.Multipart != nil {
		r, err := req.MultipartReader()
		if err != nil {
			w.t.Error(err)
			resp.WriteHeader(400)
			return
		}
		part, err := r.NextPart()
		if err != nil {
			w.t.Error(err)
			resp.WriteHeader(400)
			return
		}
		raw, err := io.ReadAll(part)
		if err != nil || part.FormName() != "file" || part.FileName() != expected.Multipart["name"] || !bytes.Equal(raw, r2Decode(w.t, expected.Multipart["bytes"])) {
			w.t.Error("nom ou octets multipart inattendus")
			resp.WriteHeader(400)
			return
		}
		if _, err := r.NextPart(); err != io.EOF {
			w.t.Error("plusieurs parties multipart")
			resp.WriteHeader(400)
			return
		}
	} else {
		data, err := io.ReadAll(req.Body)
		if err != nil || !sameRecipeJSON(data, expected.Body) {
			w.t.Errorf("corps différent à la requête %d : %s", i+1, data)
			resp.WriteHeader(400)
			return
		}
	}
	data := []byte(expected.Response.JSON)
	if expected.Response.Bytes != "" {
		data = r2Decode(w.t, expected.Response.Bytes)
	}
	media := expected.Response.Media
	if media == "" && len(expected.Response.JSON) > 0 {
		media = "application/json"
	}
	if media != "" {
		resp.Header().Set("Content-Type", media)
	}
	for name, value := range expected.Response.Headers {
		if name != "Legacy-Location" {
			resp.Header().Set(name, strings.ReplaceAll(value, "${origin}", w.base))
		}
	}
	if w.legacy && expected.Response.Headers["Legacy-Location"] != "" {
		resp.Header().Set("Location", expected.Response.Headers["Legacy-Location"])
	}
	if req.Method != "GET" && expected.Response.Status < 300 && !strings.HasSuffix(req.URL.Path, "/search/jql") {
		w.changed++
	}
	resp.Header().Set("Set-Cookie", "private="+recipeCredential)
	resp.WriteHeader(expected.Response.Status)
	if len(data) > 0 {
		resp.Write(data)
	}
}

func r2Legacy(t *testing.T, dir, service string, server *httptest.Server, steps []r2Step, client map[string]any) []json.RawMessage {
	t.Helper()
	if len(steps) == 0 {
		return nil
	}
	archive := os.Getenv("KIAO_A_LEGACY")
	if archive == "" {
		t.Fatal("KIAO_A_LEGACY doit désigner le skill historique épinglé")
	}
	spec := map[string]any{"service": service, "origin": server.URL, "credential": recipeCredential,
		"pem":   string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})),
		"steps": steps, "client": client}
	command := exec.Command("python3", filepath.Join(dir, "tests", "legacy.py"), filepath.Join(archive, "scripts"))
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "PYTHONDONTWRITEBYTECODE=1"}
	command.Stdin = bytes.NewReader(recipeJSON(t, spec))
	var failure bytes.Buffer
	command.Stderr = &failure
	raw, err := command.Output()
	if err != nil {
		t.Fatalf("client historique : %v %s", err, failure.String())
	}
	var returned []json.RawMessage
	if err := json.Unmarshal(raw, &returned); err != nil {
		t.Fatal(err)
	}
	return returned
}

// Compare the explicitly public values with the historical replies, including
// rows removed by scope filtering and wrappers that differ between the APIs.
func r2Contains(document, wanted any) bool {
	if _, ok := recipePublic(document, wanted); ok {
		return true
	}
	switch node := document.(type) {
	case map[string]any:
		for _, child := range node {
			if r2Contains(child, wanted) {
				return true
			}
		}
	case []any:
		for _, child := range node {
			if r2Contains(child, wanted) {
				return true
			}
		}
	}
	return false
}

func r2Compare(t *testing.T, tc r2Case, returned []json.RawMessage) {
	t.Helper()
	if tc.LegacyAcceptsUnverified {
		return
	}
	var raw []any
	for _, part := range returned {
		var value any
		if err := json.Unmarshal(part, &value); err != nil {
			t.Fatal(err)
		}
		raw = append(raw, value)
	}
	if tc.ExpectedBytes != "" {
		if !r2Contains(raw, map[string]any{"bytes": tc.ExpectedBytes}) {
			t.Fatal("octets différents du client historique")
		}
		return
	}
	if tc.Operation == "bitbucket.commit.build_state" {
		rank := map[string]int{"FAILED": 4, "INPROGRESS": 3, "STOPPED": 2, "SUCCESSFUL": 1}
		state, unknown := "", false
		for _, chunk := range returned {
			var page struct{ Values []struct{ State string } }
			if err := json.Unmarshal(chunk, &page); err != nil {
				t.Fatal(err)
			}
			for _, status := range page.Values {
				if rank[status.State] > rank[state] {
					state = status.State
				}
				unknown = unknown || rank[status.State] == 0
			}
		}
		if unknown && state == "SUCCESSFUL" {
			state = ""
		}
		if !sameRecipeJSON(recipeJSON(t, map[string]string{"state": state}), tc.Expected) {
			t.Fatal("priorité historique différente")
		}
		return
	}
	if len(tc.Expected) > 0 {
		var expected map[string]any
		if err := json.Unmarshal(tc.Expected, &expected); err != nil {
			t.Fatal(err)
		}
		for key, item := range expected {
			found := r2Contains(raw, item)
			if collection, ok := item.([]any); ok {
				found = true
				for _, row := range collection {
					found = found && r2Contains(raw, row)
				}
			}
			if !found {
				t.Fatalf("champ de parité historique absent : %s (%v)", key, item)
			}
		}
	}
}

func readbackSteps(t *testing.T, raw json.RawMessage) []r2Step {
	t.Helper()
	if len(raw) == 0 {
		return nil
	}
	var data []r2Step
	if raw[0] == '{' {
		var single r2Step
		if err := json.Unmarshal(raw, &single); err != nil {
			t.Fatal(err)
		}
		return []r2Step{single}
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLotA2Recipe(t *testing.T) {
	dir := os.Getenv("KIAO_A_PACKAGE")
	if dir == "" {
		t.Fatal("dépôt candidat requis")
	}
	var spec r2Spec
	readRecipeJSON(t, filepath.Join(dir, "tests", "r2.json"), &spec)
	var primary recipe
	readRecipeJSON(t, filepath.Join(dir, "tests", "recette.json"), &primary)
	store, reg := recipeStore(t)
	_ = store
	commit, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	rec, err := reg.Import(dir, strings.TrimSpace(string(commit)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Approve(rec.Revision); err != nil {
		t.Fatal(err)
	}
	for op := range primary.Blocked {
		if len(spec.Cases[op]) == 0 {
			t.Fatalf("ancienne lacune sans scénario : %s", op)
		}
	}
	ids := make([]string, 0, len(spec.Cases))
	for id := range spec.Cases {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			for _, tc := range spec.Cases[id] {
				t.Run(tc.Scenario, func(t *testing.T) { runR2Case(t, dir, primary, reg, rec, tc) })
			}
		})
	}
}

func r2Values(parameters map[string]any) map[string][]any {
	values := make(map[string][]any)
	for k, v := range parameters {
		values["/"+escape(k)] = []any{v}
	}
	return values
}

func runR2Case(t *testing.T, dir string, spec recipe, reg *Registry, rec Receipt, tc r2Case) {
	t.Helper()
	mode, service := spec.Authentication.Mode, rec.Integration
	readback := readbackSteps(t, tc.ReadbackJSON)
	old := &r2Witness{t: t, mode: mode, legacy: true}
	legacy := httptest.NewTLSServer(old)
	defer legacy.Close()
	old.base = legacy.URL
	old.configure(tc.Legacy, readback, tc.Mutations)
	result := r2Legacy(t, dir, service, legacy, tc.Legacy, tc.Client)
	r2Compare(t, tc, result)
	oldRead := r2Legacy(t, dir, service, legacy, readback, nil)
	old.counts(t, len(tc.Legacy)+len(readback), tc.Mutations)

	for _, caller := range []string{"agent", "system-script"} {
		t.Run(caller, func(t *testing.T) {
			witness := &r2Witness{t: t, mode: mode}
			provider := httptest.NewTLSServer(witness)
			defer provider.Close()
			witness.base = provider.URL
			store, _ := recipeStore(t)
			connection := Connection{BaseURL: provider.URL, Type: spec.Authentication.ConnectionType, Mode: mode, AuthScheme: spec.Authentication.Scheme, Secret: recipeCredential}
			if mode == "basic" {
				connection.User = "recipe-owner"
			}
			if err := ConfigureConnection(store, "recipe-r2", bytes.NewReader(recipeJSON(t, connection))); err != nil {
				t.Fatal(err)
			}
			tls := provider.Client().Transport
			broker := &Broker{Registry: reg, Store: store, Transport: tls, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			main := Grant{Approval: rec.Revision, OperationID: tc.Operation, Resource: tc.Resource, Connection: "recipe-r2", ParameterValues: r2Values(tc.Parameters)}
			for _, target := range tc.Grant.RedirectTargets {
				target.URL = strings.ReplaceAll(target.URL, "${origin}", provider.URL)
				main.RedirectTargets = append(main.RedirectTargets, target)
			}
			grants := []Grant{main}
			for _, extra := range tc.ExtraGrants {
				resource := extra.Resource
				if resource == nil {
					resource = tc.Resource
				}
				grants = append(grants, Grant{Approval: rec.Revision, OperationID: extra.Operation, Resource: resource,
					Connection: "recipe-r2", ParameterValues: r2Values(extra.Parameters)})
			}
			session, err := broker.Open(grants, func() bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			socket := recipeSocket(t, session)
			handle := ""
			invoke := func(call r2Call, resource map[string]any, options map[string]any, occupied bool) {
				t.Helper()
				parameters := call.Parameters
				if parameters == nil {
					parameters = map[string]any{}
				}
				if parameters["handle"] == "${handle}" {
					parameters = map[string]any{"handle": handle}
				}
				envelope := recipeCall{Integration: service, Operation: call.Operation, Resource: resource, Parameters: parameters}
				command := exec.Command("sh", filepath.Join(dir, "scripts", "appel.sh"))
				var output string
				if len(options) > 0 {
					args := []string{filepath.Join(dir, "scripts", "bytes.py")}
					if options["output"] == true {
						output = filepath.Join(t.TempDir(), "artifact")
						if occupied {
							if err := os.WriteFile(output, []byte("occupied"), 0600); err != nil {
								t.Fatal(err)
							}
						}
						args = append(args, "--output", output)
					}
					for _, key := range []string{"head", "tail"} {
						if value, ok := options[key].(float64); ok {
							args = append(args, "--"+key, strconv.Itoa(int(value)))
						}
					}
					if options["implicit"] == true {
						args = append(args, "--implicit-step")
					}
					command = exec.Command("python3", args...)
				}
				command.Env = []string{"PATH=" + os.Getenv("PATH"), "KIAO_CHANNEL_SOCKET=" + socket}
				command.Stdin = bytes.NewReader(recipeJSON(t, envelope))
				body, err := command.Output()
				if occupied {
					if err == nil {
						t.Fatal("fichier existant accepté")
					}
					stored, readErr := os.ReadFile(output)
					if readErr != nil || string(stored) != "occupied" {
						t.Fatal("fichier existant modifié")
					}
					return
				}
				if call.Status == 1 {
					if err == nil || len(body) != 0 {
						t.Fatal("sélection implicite acceptée")
					}
					return
				}
				if call.Status >= 400 {
					var failure struct {
						Status int
						Code   string
					}
					if err == nil || json.Unmarshal(body, &failure) != nil || failure.Status != call.Status || failure.Code == "" {
						t.Fatalf("échec attendu HTTP %d, reçu %v %s", call.Status, err, body)
					}
					return
				}
				if err != nil {
					t.Fatalf("appel délégué %s : %v %s, après %d envois", call.Operation, err, body, witness.cursor)
				}
				if output != "" {
					body, err = os.ReadFile(output)
					if err != nil {
						t.Fatal(err)
					}
				}
				if bytes.Contains(body, []byte(recipeCredential)) || bytes.Contains(body, []byte("private-a2")) || bytes.Contains(body, []byte("witness-private")) {
					t.Fatal("champ fournisseur privé rendu")
				}
				switch {
				case call.AcceptHandle:
					var token map[string]string
					if json.Unmarshal(body, &token) != nil || len(token) != 1 || token["handle"] == "" {
						t.Fatal("handle opaque attendu")
					}
					handle = token["handle"]
				case call.ExpectedBytes != "":
					if !bytes.Equal(body, r2Decode(t, call.ExpectedBytes)) {
						t.Fatal("octets délégués différents")
					}
				default:
					if !sameRecipeJSON(body, call.Expected) {
						t.Fatalf("sortie %s, attendu %s", body, call.Expected)
					}
				}
			}
			witness.configure(tc.Provider, readback, tc.Mutations)
			if len(tc.Calls) > 0 {
				for _, call := range tc.Calls {
					invoke(call, tc.Resource, nil, false)
				}
			} else {
				invoke(tc.r2Call, tc.Resource, tc.Client, false)
			}
			newState := r2Legacy(t, dir, service, provider, readback, nil)
			if !reflect.DeepEqual(newState, oldRead) {
				t.Fatal("relecture d’état différente")
			}
			witness.counts(t, len(tc.Provider)+len(readback), tc.Mutations)
			altered := make(map[string]any, len(tc.Resource))
			for key, value := range tc.Resource {
				altered[key] = value
			}
			altered["type"] = "outside-grant"
			witness.configure(nil, nil, 0)
			invoke(r2Call{Operation: tc.Operation, Parameters: tc.Parameters, Status: 403}, altered, nil, false)
			witness.counts(t, 0, 0)
			if tc.Operation == "bitbucket.pr.merge_status" && tc.Scenario == "success" {
				before := socket
				sameCall := r2Call{Operation: tc.Operation, Parameters: map[string]any{"handle": handle}, Status: 403}
				invoke(r2Call{Operation: tc.Operation, Parameters: map[string]any{"handle": "unknown"}, Status: 403}, tc.Resource, nil, false)
				other, err := broker.Open(grants, func() bool { return true })
				if err != nil {
					t.Fatal(err)
				}
				socket = recipeSocket(t, other)
				invoke(sameCall, tc.Resource, nil, false)
				socket = before
				changed := connection
				changed.Secret = "rotated-recipe-a2"
				if err := ConfigureConnection(store, "recipe-r2", bytes.NewReader(recipeJSON(t, changed))); err != nil {
					t.Fatal(err)
				}
				invoke(sameCall, tc.Resource, nil, false)
				witness.counts(t, 0, 0)
			}
			if tc.Client["output"] == true {
				invoke(tc.r2Call, tc.Resource, tc.Client, true)
				witness.counts(t, 0, 0)
			}
			for _, no := range tc.Negative {
				witness.configure(no.Provider, nil, no.Mutations)
				parameters := no.Parameters
				if parameters == nil {
					parameters = tc.Parameters
				}
				options := map[string]any(nil)
				if no.Status == 1 {
					options = tc.Client
				}
				invoke(r2Call{Operation: tc.Operation, Parameters: parameters, Status: no.Status}, tc.Resource, options, false)
				witness.counts(t, len(no.Provider), no.Mutations)
			}
		})
	}
}
