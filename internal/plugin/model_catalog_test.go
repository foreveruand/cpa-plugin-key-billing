package plugin

import (
	"encoding/json"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"cpa-key-billing/internal/billing"
)

func TestCatalogEnrichesSortedModelsWithCustomMetadataAndPrice(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{})
	context := int64(12345)
	_, err := app.store.UpsertPrice(billing.CustomPrice{
		ModelID: "custom-model", Currency: billing.USD,
		PriceRates:   billing.PriceRates{InputPer1M: 2, OutputPer1M: 4},
		Capabilities: billing.ModelCapabilities{ContextLength: &context, InputModalities: []string{"text", "image"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := interceptCatalog(t, app, bearer(testAPIKey), `{"object":"list","data":[{"id":"custom-model","architecture":{"extra":true},"pricing":{"extra":"kept"}}]}`)
	var result struct {
		Data []struct {
			Context      int64 `json:"context_length"`
			Architecture struct {
				Input []string `json:"input_modalities"`
				Extra bool     `json:"extra"`
			} `json:"architecture"`
			Pricing struct {
				Prompt float64 `json:"prompt"`
				Extra  string  `json:"extra"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data) != 1 || result.Data[0].Context != context || !slices.Equal(result.Data[0].Architecture.Input, []string{"text", "image"}) || !result.Data[0].Architecture.Extra || math.Abs(result.Data[0].Pricing.Prompt-0.000002) > 1e-15 || result.Data[0].Pricing.Extra != "kept" {
		t.Fatalf("unexpected catalog: %s", body)
	}
}

// One auth file serves codex models; one config key, which host.auth.list
// omits, serves an OpenAI-compatible provider.
func catalogHost(t *testing.T) HostCaller {
	t.Helper()
	return func(method string, _ any) (json.RawMessage, error) {
		switch method {
		case hostAuthModels:
			return json.RawMessage(`{"credentials":[
				{"id":"codex-a.json","auth_index":"1","provider":"codex","models":["gpt-5.5","gpt-5.6"]},
				{"id":"openai-compatibility:compat:0","auth_index":"2","provider":"openai-compatible-compat","models":["gpt-5.5","deepseek-v4"]}]}`), nil
		case hostAuthList:
			return json.RawMessage(`{"files":[{"id":"codex-a.json","provider":"codex","path":"/auth/codex-a.json"}]}`), nil
		}
		t.Fatalf("unexpected host call %s", method)
		return nil, nil
	}
}

func catalogApp(t *testing.T, rule billing.RouteRule) *App {
	t.Helper()
	app := restrictApp(t, rule)
	app.SetHostCaller(catalogHost(t))
	return app
}

func interceptCatalog(t *testing.T, app *App, headers http.Header, body string) []byte {
	t.Helper()
	return interceptRawResponse(t, app, mustMarshal(t, ResponseInterceptRequest{RequestHeaders: headers, Body: []byte(body)}))
}

func interceptRawResponse(t *testing.T, app *App, request []byte) []byte {
	t.Helper()
	raw, err := app.HandleMethod(MethodResponseInterceptAfter, request)
	if err != nil {
		t.Fatalf("response.intercept_after error = %v", err)
	}
	var response ResponseInterceptResponse
	decodeResult(t, raw, &response)
	return response.Body
}

func catalogIDs(t *testing.T, body []byte) []string {
	t.Helper()
	catalog, ok := parseModelCatalog(body)
	if !ok {
		t.Fatalf("unparseable catalog %s", body)
	}
	return catalog.ids
}

func bearer(key string) http.Header { return http.Header{"Authorization": {"Bearer " + key}} }

func TestModelCatalogKeepsAllowedModelsInEveryFormat(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{Models: []string{"gpt-5.5", "deepseek-v4"}})
	for _, test := range []struct {
		name, body  string
		want        []string
		first, last string
	}{
		{"openai", `{"object":"list","data":[{"id":"gpt-5.5"},{"id":"gpt-5.6"},{"id":"deepseek-v4"}]}`, []string{"deepseek-v4", "gpt-5.5"}, "", ""},
		{"codex", `{"models":[{"slug":"gpt-5.6"},{"slug":"gpt-5.5"}]}`, []string{"gpt-5.5"}, "", ""},
		{"gemini", `{"models":[{"name":"models/gpt-5.5"},{"name":"models/gpt-5.6"}]}`, []string{"gpt-5.5"}, "", ""},
		{"claude", `{"data":[{"id":"claude-fable-5-dd-4v-keespeed"},{"id":"claude-fable-5-dd-5.5-tpg"},{"id":"claude-fable-5-dd-6.5-tpg"}],` +
			`"first_id":"claude-fable-5-dd-4v-keespeed","has_more":false,"last_id":"claude-fable-5-dd-6.5-tpg"}`,
			[]string{"deepseek-v4", "gpt-5.5"}, "claude-fable-5-dd-4v-keespeed", "claude-fable-5-dd-5.5-tpg"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := interceptCatalog(t, app, bearer(testAPIKey), test.body)
			if ids := catalogIDs(t, body); !slices.Equal(ids, test.want) {
				t.Fatalf("ids = %v, want %v (body=%s)", ids, test.want, body)
			}
			var bounds struct {
				FirstID string `json:"first_id"`
				LastID  string `json:"last_id"`
			}
			if err := json.Unmarshal(body, &bounds); err != nil || bounds.FirstID != test.first || bounds.LastID != test.last {
				t.Fatalf("first/last = %+v, %v", bounds, err)
			}
		})
	}
}

// A key without routing rules still receives an ascending catalog, because
// model pickers list it directly; an already sorted catalog stays untouched.
func TestModelCatalogSortsModelsForUnrestrictedKeys(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{})
	for _, test := range []struct {
		name, body string
		want       []string
		unchanged  bool
	}{
		{"openai unsorted", `{"object":"list","data":[{"id":"gpt-5.6"},{"id":"deepseek-v4"},{"id":"gpt-5.5"}]}`,
			[]string{"deepseek-v4", "gpt-5.5", "gpt-5.6"}, false},
		{"openai sorted", `{"data":[{"id":"deepseek-v4"},{"id":"gpt-5.5"},{"id":"gpt-5.6"}]}`, nil, true},
		{"codex slugs", `{"models":[{"slug":"gpt-5.6"},{"slug":"deepseek-v4"}]}`, []string{"deepseek-v4", "gpt-5.6"}, false},
		{"gemini names", `{"models":[{"name":"models/gpt-5.6"},{"name":"models/gpt-5.5"}]}`, []string{"gpt-5.5", "gpt-5.6"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := interceptCatalog(t, app, bearer(testAPIKey), test.body)
			if test.unchanged {
				if ids := catalogIDs(t, body); !slices.Equal(ids, []string{"deepseek-v4", "gpt-5.5", "gpt-5.6"}) {
					t.Fatalf("sorted catalog changed order: %s", body)
				}
				return
			}
			if ids := catalogIDs(t, body); !slices.Equal(ids, test.want) {
				t.Fatalf("ids = %v, want %v (body=%s)", ids, test.want, body)
			}
		})
	}
}

// Claude catalogs name their first and last IDs, which follow the sorted order.
func TestModelCatalogSortsClaudeBounds(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{})
	const catalog = `{"data":[{"id":"claude-fable-5-dd-6.5-tpg"},{"id":"claude-fable-5-dd-4v-keespeed"}],` +
		`"first_id":"claude-fable-5-dd-6.5-tpg","has_more":false,"last_id":"claude-fable-5-dd-4v-keespeed"}`
	body := interceptCatalog(t, app, bearer(testAPIKey), catalog)
	if ids := catalogIDs(t, body); !slices.Equal(ids, []string{"deepseek-v4", "gpt-5.6"}) {
		t.Fatalf("ids = %v (body=%s)", ids, body)
	}
	var bounds struct {
		FirstID string `json:"first_id"`
		LastID  string `json:"last_id"`
	}
	if err := json.Unmarshal(body, &bounds); err != nil {
		t.Fatal(err)
	}
	if bounds.FirstID != "claude-fable-5-dd-4v-keespeed" || bounds.LastID != "claude-fable-5-dd-6.5-tpg" {
		t.Fatalf("first/last = %+v", bounds)
	}
}

// Equal model IDs keep their original relative order.
func TestModelCatalogFilterSortsStably(t *testing.T) {
	catalog, ok := parseModelCatalog([]byte(`{"data":[{"id":"b","name":"first"},{"id":"a"},{"id":"b","name":"second"}]}`))
	if !ok {
		t.Fatal("unparseable catalog")
	}
	body, listed := catalog.filter([]bool{true, true, true})
	if listed != 3 {
		t.Fatalf("listed = %d, want 3", listed)
	}
	var result struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	want := []struct{ id, name string }{{"a", ""}, {"b", "first"}, {"b", "second"}}
	if len(result.Data) != len(want) {
		t.Fatalf("entries = %+v", result.Data)
	}
	for i, entry := range result.Data {
		if entry.ID != want[i].id || entry.Name != want[i].name {
			t.Fatalf("entry %d = %+v, want %+v", i, entry, want[i])
		}
	}
}

// A key removed from CLIProxyAPI keeps its routing rules, so its catalog stays
// filtered instead of listing every model the proxy serves.
func TestModelCatalogFiltersDeletedKeys(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{DeniedModels: []string{"gpt-5.6"}})
	if _, err := app.store.SyncKeys([]string{"sk-other-key"}, false); err != nil {
		t.Fatalf("SyncKeys error = %v", err)
	}
	body := interceptCatalog(t, app, bearer(testAPIKey), `{"data":[{"id":"gpt-5.5"},{"id":"gpt-5.6"}]}`)
	if ids := catalogIDs(t, body); !slices.Equal(ids, []string{"gpt-5.5"}) {
		t.Fatalf("ids = %v, want [gpt-5.5] (body=%s)", ids, body)
	}
}

func TestModelCatalogFollowsTheAuthenticatedKey(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{DeniedModels: []string{"gpt-5.6"}})
	const catalog = `{"data":[{"id":"gpt-5.5"},{"id":"gpt-5.6"}]}`
	for _, test := range []struct {
		name     string
		headers  http.Header
		filtered bool
	}{
		{"bearer", bearer(testAPIKey), true},
		{"bearer lowercase", http.Header{"authorization": {"Bearer " + testAPIKey}}, true},
		{"raw authorization", http.Header{"Authorization": {testAPIKey}}, true},
		{"raw authorization lowercase", http.Header{"authorization": {testAPIKey}}, true},
		{"x-api-key lowercase", http.Header{"x-api-key": {testAPIKey}}, true},
		{"x-goog-api-key lowercase", http.Header{"x-goog-api-key": {testAPIKey}}, true},
		{"unknown key first", http.Header{"Authorization": {"Bearer sk-unknown"}, "X-Api-Key": {testAPIKey}}, true},
		{"untracked key", bearer("sk-unknown"), false},
		{"management panel", http.Header{"Authorization": {"Bearer " + testAPIKey}, "Referer": {"https://cpa.example/management.html#/system"}}, false},
		{"oh-my-cpa backend", http.Header{"Authorization": {"Bearer " + testAPIKey}, "User-Agent": {"Oh-My-CPA/1.2.3-dev"}}, false},
		{"other product", http.Header{"Authorization": {"Bearer " + testAPIKey}, "User-Agent": {"Oh-My-CPA-Helper/0.1.0"}}, true},
		{"explicit request", http.Header{"Authorization": {"Bearer " + testAPIKey}, http.CanonicalHeaderKey(modelCatalogHeader): {"all"}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := interceptCatalog(t, app, test.headers, catalog)
			filtered := false
			if body != nil {
				filtered = len(catalogIDs(t, body)) < 2
			}
			if filtered != test.filtered {
				t.Fatalf("filtered = %v, want %v (body=%s)", filtered, test.filtered, body)
			}
		})
	}

	raw, err := app.HandleMethod(MethodResponseInterceptAfter, mustMarshal(t, ResponseInterceptRequest{
		Model: "gpt-5.6", RequestedModel: "gpt-5.6", RequestHeaders: bearer(testAPIKey), Body: []byte(catalog),
	}))
	if err != nil {
		t.Fatal(err)
	}
	var response ResponseInterceptResponse
	if decodeResult(t, raw, &response); response.Body != nil {
		t.Fatalf("execution response was rewritten: %s", response.Body)
	}
}

func TestModelCatalogPrefersTheReportedCallerScope(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{DeniedModels: []string{"gpt-5.6"}})
	scope := func(value any) map[string]any { return map[string]any{MetadataCallerScope: value} }
	for _, test := range []struct {
		name     string
		metadata map[string]any
		headers  http.Header
		filtered bool
	}{
		{"key in the query string", scope(flowScope()), nil, true},
		{"unused key in the headers", scope(flowScope()), bearer("sk-unknown"), true},
		{"untracked caller", scope(billing.CallerScope("sk-unknown")), bearer(testAPIKey), false},
		{"blank caller", scope(""), bearer(testAPIKey), false},
		{"null caller", scope(nil), bearer(testAPIKey), false},
		{"metadata without a caller", map[string]any{MetadataRequestPath: "/v1/models"}, bearer(testAPIKey), true},
		{"management panel", scope(flowScope()), http.Header{"Referer": {"https://cpa.example/management.html#/system"}}, false},
		{"explicit request", scope(flowScope()), http.Header{http.CanonicalHeaderKey(modelCatalogHeader): {"all"}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := interceptRawResponse(t, app, mustMarshal(t, ResponseInterceptRequest{
				Kind: ResponseKindModelList, RequestHeaders: test.headers, Metadata: test.metadata,
				Body: []byte(`{"data":[{"id":"gpt-5.5"},{"id":"gpt-5.6"}]}`),
			}))
			if filtered := body != nil; filtered != test.filtered {
				t.Fatalf("filtered = %v, want %v (body=%s)", filtered, test.filtered, body)
			}
		})
	}
}

func TestResponseInterceptDecodesOnlyModelCatalogs(t *testing.T) {
	app := catalogApp(t, billing.RouteRule{DeniedModels: []string{"gpt-5.6"}})
	headers := `"RequestHeaders":` + string(mustMarshal(t, bearer(testAPIKey)))
	catalog := headers + `,"Body":` + string(mustMarshal(t, []byte(`{"data":[{"id":"gpt-5.5"},{"id":"gpt-5.6"}]}`)))
	undecodable := headers + `,"Body":"not base64!"`

	for _, test := range []struct{ name, request string }{
		{"leading execution", `{"Kind":"execution",` + undecodable + `}`},
		{"leading count_tokens", `{"Kind":"count_tokens",` + undecodable + `}`},
		{"leading unknown kind", `{"Kind":"future_kind",` + undecodable + `}`},
		{"trailing execution", `{` + undecodable + `,"Kind":"execution"}`},
		{"trailing unknown kind", `{` + undecodable + `,"Kind":"future_kind"}`},
		{"spaced execution", `{ "Kind" : "execution" , ` + undecodable + ` }`},
		{"older host execution", `{"Model":"gpt-5.6",` + undecodable + `}`},
		{"empty kind with a requested model", `{"Kind":"","RequestedModel":"gpt-5.6",` + undecodable + `}`},
		{"unscanned execution body", `{"Kind":"execution",` + headers + `,"Body":"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if body := interceptRawResponse(t, app, []byte(test.request)); body != nil {
				t.Fatalf("response was rewritten: %s", body)
			}
		})
	}

	for _, test := range []struct{ name, prefix, suffix string }{
		{"leading model_list", `{"Kind":"model_list",`, `}`},
		{"trailing model_list", `{`, `,"Kind":"model_list"}`},
		{"spaced model_list", `{ "Kind" : "model_list" , `, ` }`},
		{"model_list naming a model", `{"Kind":"model_list","Model":"gpt-5.6",`, `}`},
		{"older host catalog", `{`, `}`},
		{"empty kind", `{"Kind":"",`, `}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := interceptRawResponse(t, app, []byte(test.prefix+catalog+test.suffix))
			if ids := catalogIDs(t, body); !slices.Equal(ids, []string{"gpt-5.5"}) {
				t.Fatalf("ids = %v, want only gpt-5.5", ids)
			}
			if _, err := app.HandleMethod(MethodResponseInterceptAfter, []byte(test.prefix+undecodable+test.suffix)); err == nil {
				t.Fatal("an undecodable catalog body was accepted")
			}
		})
	}
}

func BenchmarkInterceptExecutionResponse(b *testing.B) {
	cfg := billing.DefaultConfig()
	cfg.Enabled = true
	cfg.StateFile = filepath.Join(b.TempDir(), "state.db")
	app := newApp(billing.NewStore(openRepository, nil))
	b.Cleanup(app.Shutdown)
	if err := app.store.Configure(cfg); err != nil {
		b.Fatal(err)
	}
	body, err := json.Marshal(make([]byte, 1<<20))
	if err != nil {
		b.Fatal(err)
	}
	for _, bench := range []struct{ name, request string }{
		{"leading_kind", `{"Kind":"execution","Model":"gpt-5.6","Body":` + string(body) + `}`},
		{"without_kind", `{"Model":"gpt-5.6","Body":` + string(body) + `}`},
	} {
		b.Run(bench.name, func(b *testing.B) {
			raw := []byte(bench.request)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := app.interceptResponse(raw); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestModelCatalogKeepsModelsServedByAllowedCredentials(t *testing.T) {
	const catalog = `{"data":[{"id":"gpt-5.5"},{"id":"gpt-5.6"},{"id":"deepseek-v4"},{"id":"claude-opus-5"}]}`
	for _, test := range []struct {
		name string
		rule billing.RouteRule
		want []string
	}{
		{"auth file category", billing.RouteRule{
			CredentialProviders: []billing.CredentialProviderSelector{{Source: billing.CredentialSourceAuthFiles, Provider: "codex"}},
		}, []string{"gpt-5.5", "gpt-5.6"}},
		{"config key category and models", billing.RouteRule{
			Models:              []string{"gpt-5.5", "gpt-5.6"},
			CredentialProviders: []billing.CredentialProviderSelector{{Source: billing.CredentialSourceAIProviders, Provider: "openai-compatible-compat"}},
		}, []string{"gpt-5.5"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := interceptCatalog(t, catalogApp(t, test.rule), bearer(testAPIKey), catalog)
			if ids := catalogIDs(t, body); !slices.Equal(ids, test.want) {
				t.Fatalf("ids = %v, want %v", ids, test.want)
			}
		})
	}
}
