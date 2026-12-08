package httpbroker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"kiao/worker/internal/core/credentials"
)

type recipe struct {
	Authentication struct {
		Scheme, Mode, ConnectionType string
	}
	Cases   map[string]recipeCase
	Blocked map[string]string
}

type recipeCall struct {
	Integration string         `json:"integration"`
	Operation   string         `json:"operation"`
	Resource    map[string]any `json:"resource"`
	Parameters  map[string]any `json:"parameters"`
}

type wireRequest struct {
	Method, Path string
	Query        map[string]any
	Body         json.RawMessage
}

type recipeCase struct {
	Legacy                         string
	Call                           recipeCall
	Request, LegacyRequest         wireRequest
	Provider, Expected, Foreign    json.RawMessage
	ProviderFailure, BadParameters json.RawMessage
	Status, LegacyStatus           int
	Pagination                     string
	Mutation, Conflict             bool
	VerifyState                    map[string]any
	LegacyProjection               map[string]string
}

func readRecipeJSON(t *testing.T, file string, value any) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatal(err)
	}
}

func recipeJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func sameRecipeJSON(a, b []byte) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func (w wireRequest) query() url.Values {
	q := make(url.Values)
	for name, value := range w.Query {
		q.Set(name, fmt.Sprint(value))
	}
	return q
}

const recipeCredential = "m3-local-credential-witness"

type recipeProvider struct {
	mu           sync.Mutex
	hits, writes int
	state        []byte
	base         string
	test         *testing.T
	scenario     recipeCase
	legacy       bool
	fault        string
	mode         string
}

func (f *recipeProvider) snapshot() (int, int, []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits, f.writes, bytes.Clone(f.state)
}

func (f *recipeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := f.scenario
	want, payload, status := q.Request, q.Provider, q.Status
	if f.legacy {
		want, status = q.LegacyRequest, q.LegacyStatus
	}
	f.hits++
	expectedQuery := want.query()
	if q.Pagination != "" && f.hits > 1 {
		expectedQuery.Set(q.Pagination, fmt.Sprint(f.hits))
	}
	raw, err := io.ReadAll(r.Body)
	user, password, basic := r.BasicAuth()
	authOK := r.Header.Get("Authorization") == "Bearer "+recipeCredential
	if f.mode == "basic" {
		authOK = basic && user == "recipe-owner" && password == recipeCredential
	}
	if err != nil || !authOK || r.Method != want.Method || r.URL.Path != want.Path ||
		r.URL.Query().Encode() != expectedQuery.Encode() || !sameRecipeJSON(raw, want.Body) {
		f.test.Errorf("étape %d, requête fournisseur différente, méthode %s et chemin %s", f.hits, r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Set-Cookie", "private="+recipeCredential)
	switch f.fault {
	case "foreign":
		payload = q.Foreign
	case "incomplete":
		payload = q.ProviderFailure
	case "stale":
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, recipeCredential)
		return
	}
	if q.Mutation {
		f.writes++
		f.state = bytes.Clone(raw)
		if len(raw) == 0 {
			f.state = bytes.Clone(payload)
		}
	}
	if q.Pagination != "" {
		var response map[string]any
		if err := json.Unmarshal(payload, &response); err != nil {
			f.test.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch {
		case f.fault == "wrong-filter" && f.hits == 1:
			expectedQuery.Set("pagelen", "100")
			fallthrough
		case f.hits == 1 || f.fault == "over-budget":
			expectedQuery.Set(q.Pagination, fmt.Sprint(f.hits+1))
			path := r.URL.Path
			if f.fault == "wrong-path" {
				path += "/other"
			}
			response["next"] = f.base + path + "?" + expectedQuery.Encode()
		}
		payload = recipeJSON(f.test, response)
	}
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		w.Write(payload)
	}
}

// Compare the common public fields against the historical response, ignoring extra provider fields.
func recipePublic(value, shape any) (any, bool) {
	switch structure := shape.(type) {
	case map[string]any:
		fields, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		result := make(map[string]any, len(structure))
		for name, want := range structure {
			got, ok := recipePublic(fields[name], want)
			if !ok {
				return nil, false
			}
			result[name] = got
		}
		return result, true
	case []any:
		rows, ok := value.([]any)
		if !ok || len(rows) != len(structure) {
			return nil, false
		}
		result := make([]any, len(rows))
		for i, row := range rows {
			got, ok := recipePublic(row, structure[i])
			if !ok {
				return nil, false
			}
			result[i] = got
		}
		return result, true
	default:
		return value, reflect.DeepEqual(value, shape)
	}
}

func compareLegacyReply(t *testing.T, raw []byte, scenario recipeCase) {
	t.Helper()
	var response, expected any
	if json.Unmarshal(raw, &response) != nil || json.Unmarshal(scenario.Expected, &expected) != nil {
		t.Fatal("recette historique non JSON")
	}
	for name, pointer := range scenario.LegacyProjection {
		value, ok := at(response, pointer)
		if !ok {
			t.Fatalf("champ historique %s absent", pointer)
		}
		if _, ok := recipePublic(value, expected.(map[string]any)[name]); !ok {
			t.Fatalf("projection historique %s différente de la comparaison", name)
		}
	}
}

func runRecipeLegacy(t *testing.T, server *httptest.Server, scenario recipeCase, mode string) {
	t.Helper()
	target := scenario.LegacyRequest
	for page := 0; ; page++ {
		req, err := http.NewRequest(target.Method, server.URL+target.Path+"?"+target.query().Encode(), bytes.NewReader(target.Body))
		if err != nil {
			t.Fatal(err)
		}
		if mode == "basic" {
			req.SetBasicAuth("recipe-owner", recipeCredential)
		} else {
			req.Header.Set("Authorization", "Bearer "+recipeCredential)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != scenario.LegacyStatus {
			t.Fatalf("recette historique: HTTP %d, attendu %d", resp.StatusCode, scenario.LegacyStatus)
		}
		if resp.StatusCode != http.StatusNoContent {
			compareLegacyReply(t, payload, scenario)
		}
		if scenario.Pagination == "" {
			return
		}
		var link struct{ Next string }
		if err := json.Unmarshal(payload, &link); err != nil {
			t.Fatal(err)
		}
		if link.Next == "" {
			return
		}
		next, err := url.Parse(link.Next)
		if err != nil || page > 1 || next.Host != req.URL.Host || next.Scheme != "https" {
			t.Fatal("lien du témoin historique invalide")
		}
		target.Query[scenario.Pagination] = next.Query().Get(scenario.Pagination)
	}
}

func recipeStore(t *testing.T) (*credentials.Store, *Registry) {
	t.Helper()
	store, err := credentials.Open(t.TempDir(), filepath.Join(t.TempDir(), "account"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := OpenRegistry(store.Location())
	if err != nil {
		t.Fatal(err)
	}
	return store, registry
}

func recipeSocket(t *testing.T, session *Session) string {
	t.Helper()
	folder, err := os.MkdirTemp("", "kiao-a-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(folder) })
	path := filepath.Join(folder, "m3.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: session}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return path
}

func repeatRecipeItems(t *testing.T, body []byte) []byte {
	t.Helper()
	var data struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		t.Fatal(err)
	}
	data.Items = append(data.Items, data.Items...)
	return recipeJSON(t, data)
}

func TestLotARecipe(t *testing.T) {
	dir := os.Getenv("KIAO_A_PACKAGE")
	if dir == "" {
		t.Fatal("KIAO_A_PACKAGE doit désigner le dépôt candidat")
	}
	var spec recipe
	readRecipeJSON(t, filepath.Join(dir, "tests", "recette.json"), &spec)
	repoCommand := exec.Command("git", "-C", dir, "rev-parse", "HEAD")
	commit, err := repoCommand.Output()
	if err != nil {
		t.Fatal(err)
	}
	_, registry := recipeStore(t)
	receipt, err := registry.Import(dir, strings.TrimSpace(string(commit)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Approve(receipt.Revision); err != nil {
		t.Fatal(err)
	}
	var example, refused recipeCall
	readRecipeJSON(t, filepath.Join(dir, "examples", "autorise.json"), &example)
	readRecipeJSON(t, filepath.Join(dir, "examples", "hors-perimetre.json"), &refused)
	var manifest struct{ Operations map[string]json.RawMessage }
	readRecipeJSON(t, filepath.Join(dir, "kiao-broker.json"), &manifest)
	if len(spec.Cases) != len(manifest.Operations) {
		t.Fatal("couverture recette/manifeste divergente")
	}
	for id := range spec.Blocked {
		if _, ok := manifest.Operations[id]; ok {
			t.Fatalf("%s est classée en attente", id)
		}
	}
	ids := make([]string, 0, len(spec.Cases))
	for id := range spec.Cases {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		scenario := spec.Cases[id]
		t.Run(id, func(t *testing.T) {
			op, err := registry.Resolve(receipt.Revision, id)
			if err != nil {
				t.Fatal(err)
			}
			if op.Method != scenario.Request.Method || scenario.Call.Operation != id || scenario.Legacy == "" {
				t.Fatal("opération et recette divergentes")
			}
			legacy := scenario
			legacy.LegacyRequest.Query = make(map[string]any)
			for k, v := range scenario.LegacyRequest.Query {
				legacy.LegacyRequest.Query[k] = v
			}
			oldFixture := &recipeProvider{test: t, scenario: legacy, legacy: true, mode: spec.Authentication.Mode}
			oldServer := httptest.NewTLSServer(oldFixture)
			t.Cleanup(oldServer.Close)
			oldFixture.base = oldServer.URL
			runRecipeLegacy(t, oldServer, scenario, spec.Authentication.Mode)
			oldHits, oldWrites, oldState := oldFixture.snapshot()
			for _, caller := range []string{"agent", "system-script"} {
				t.Run(caller, func(t *testing.T) {
					var deniedExample *recipeCall
					if example.Operation == id {
						if !sameRecipeJSON(recipeJSON(t, example), recipeJSON(t, scenario.Call)) {
							t.Fatal("l’exemple autorisé diffère de sa recette")
						}
						deniedExample = &refused
					}
					exerciseRecipe(t, dir, registry, receipt, scenario, spec, oldHits, oldWrites, oldState, deniedExample)
				})
			}
		})
	}
}

func exerciseRecipe(t *testing.T, dir string, registry *Registry, receipt Receipt, scenario recipeCase, spec recipe, oldHits, oldWrites int, oldState []byte, deniedExample *recipeCall) {
	t.Helper()
	parameters := make(map[string][]any)
	for name, value := range scenario.Call.Parameters {
		parameters["/"+escape(name)] = []any{value}
	}
	grant := Grant{Approval: receipt.Revision, OperationID: scenario.Call.Operation, Resource: scenario.Call.Resource,
		Connection: "fixture-connection", ParameterValues: parameters}
	store, _ := recipeStore(t)
	handler := &recipeProvider{test: t, scenario: scenario, mode: spec.Authentication.Mode}
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	handler.base = server.URL
	connection := Connection{Type: spec.Authentication.ConnectionType, AuthScheme: spec.Authentication.Scheme,
		Mode: spec.Authentication.Mode, BaseURL: server.URL, Secret: recipeCredential}
	if connection.Mode == "basic" {
		connection.User = "recipe-owner"
	}
	if err := ConfigureConnection(store, grant.Connection, bytes.NewReader(recipeJSON(t, connection))); err != nil {
		t.Fatal(err)
	}
	broker := &Broker{Registry: registry, Store: store, Transport: server.Client().Transport, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	session, err := broker.Open([]Grant{grant}, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	// Both caller profiles receive the same deployed shell client and Unix socket.
	socket := recipeSocket(t, session)
	check := func(fault string, call recipeCall, status int, expected []byte, dispatches, writes int) {
		t.Helper()
		handler.mu.Lock()
		handler.fault, handler.hits, handler.writes, handler.state = fault, 0, 0, nil
		handler.mu.Unlock()
		cmd := exec.Command("sh", filepath.Join(dir, "scripts", "appel.sh"))
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "KIAO_CHANNEL_SOCKET=" + socket}
		cmd.Stdin = bytes.NewReader(recipeJSON(t, call))
		stdout, err := cmd.Output()
		if status >= 400 {
			var rejection struct {
				Code   string
				Status int
			}
			if err == nil || json.Unmarshal(stdout, &rejection) != nil || rejection.Status != status || rejection.Code == "" {
				t.Fatalf("faute %s: HTTP attendu %d, retour du client %v, %s", fault, status, err, stdout)
			}
		} else if err != nil || !sameRecipeJSON(stdout, expected) {
			t.Fatalf("projection différente: %v, %s, attendu %s", err, stdout, expected)
		}
		hits, applied, state := handler.snapshot()
		if hits != dispatches || applied != writes || bytes.Contains(stdout, []byte(recipeCredential)) ||
			bytes.Contains(stdout, []byte("private-field-witness")) {
			t.Fatalf("faute %s: appels=%d/%d mutations=%d/%d", fault, hits, dispatches, applied, writes)
		}
		if writes != 0 {
			if !sameRecipeJSON(state, oldState) {
				t.Fatalf("état final différent de la recette historique")
			}
			value, err := parseJSON(state)
			if err != nil {
				t.Fatal(err)
			}
			for pointer, want := range scenario.VerifyState {
				got, ok := at(value, pointer)
				if !ok || !sameJSON(got, want) {
					t.Fatalf("état final inattendu à %s", pointer)
				}
			}
		}
	}
	expected := []byte(scenario.Expected)
	if scenario.Pagination != "" {
		expected = repeatRecipeItems(t, expected)
	}
	check("", scenario.Call, scenario.Status, expected, oldHits, oldWrites)
	denied := scenario.Call
	denied.Resource = make(map[string]any, len(scenario.Call.Resource))
	for key, value := range scenario.Call.Resource {
		denied.Resource[key] = value
	}
	denied.Resource["type"] = "hors-périmètre"
	check("ungranted", denied, 403, nil, 0, 0)
	if deniedExample != nil {
		check("foreign-resource", *deniedExample, 403, nil, 0, 0)
	}
	unbound := scenario.Call
	unbound.Parameters = map[string]any{"unexpected": "refus"}
	check("unknown-parameter", unbound, 400, nil, 0, 0)
	if len(scenario.BadParameters) != 0 {
		var args map[string]any
		if err := json.Unmarshal(scenario.BadParameters, &args); err != nil {
			t.Fatal(err)
		}
		unbound.Parameters = args
		code := 400
		for k, v := range scenario.Call.Parameters {
			if x, ok := args[k]; ok && !sameJSON(x, v) {
				code = 403
				break
			}
		}
		check("parameter-scope", unbound, code, nil, 0, 0)
	}
	if len(scenario.Foreign) != 0 {
		check("foreign", scenario.Call, 502, nil, 1, 0)
	}
	if len(scenario.ProviderFailure) != 0 {
		check("incomplete", scenario.Call, 502, nil, 1, 0)
	}
	if scenario.Conflict {
		check("stale", scenario.Call, 409, nil, 1, 0)
	}
	if scenario.Pagination != "" {
		check("wrong-filter", scenario.Call, 502, nil, 1, 0)
		check("wrong-path", scenario.Call, 502, nil, 1, 0)
		check("over-budget", scenario.Call, 502, nil, 3, 0)
	}
}
