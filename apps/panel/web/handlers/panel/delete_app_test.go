package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"

	"tracer/apps/panel/internal/dbmanager"
	"tracer/apps/panel/internal/domain"
	authsvc "tracer/apps/panel/internal/services/auth"
	panelsvc "tracer/apps/panel/internal/services/panel"
	usersvc "tracer/apps/panel/internal/services/user"
	"tracer/apps/panel/internal/testutil"
	authmw "tracer/apps/panel/web/middleware/auth"
	"tracer/libs/types"
)

func TestDeleteAppWithUserAPIKey(t *testing.T) {
	handler, svc, mgr, apiKey := deleteAppHandler(t)

	rr := deleteAppRequest(handler, apiKey, "cyberpass", "backend-staging")
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204 (body: %s)", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("HX-Redirect"); got != "/panel/collectors/cyberpass" {
		t.Fatalf("HX-Redirect = %q, want /panel/collectors/cyberpass", got)
	}

	raw, err := svc.FetchCollectorConfig(t.Context(), "cyberpass")
	if err != nil {
		t.Fatalf("fetch config: %v", err)
	}
	if containsApp(t, raw, "backend-staging") {
		t.Fatalf("config still contains the deleted app: %s", raw)
	}
	apps, err := mgr.ListApps("cyberpass")
	if err != nil {
		t.Fatalf("list apps: %v", err)
	}
	if len(apps) != 0 {
		t.Fatalf("app stores after delete = %v, want none", apps)
	}
	if _, err := os.Stat(mgr.AppDBPath("cyberpass", "backend-staging")); !os.IsNotExist(err) {
		t.Fatalf("app store still exists after delete: %v", err)
	}

	again := deleteAppRequest(handler, apiKey, "cyberpass", "backend-staging")
	if again.Code != http.StatusNoContent {
		t.Fatalf("second delete status = %d, want 204 (body: %s)", again.Code, again.Body.String())
	}
}

func TestDeleteAppMapsInvalidNamesAndUnknownCollector(t *testing.T) {
	handler, _, _, apiKey := deleteAppHandler(t)

	cases := []struct {
		name       string
		collector  string
		app        string
		wantStatus int
	}{
		{name: "invalid collector", collector: "bad name", app: "backend-staging", wantStatus: http.StatusBadRequest},
		{name: "invalid app", collector: "cyberpass", app: "bad name", wantStatus: http.StatusBadRequest},
		{name: "unknown collector", collector: "nope", app: "backend-staging", wantStatus: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := deleteAppRequest(handler, apiKey, tc.collector, tc.app)
			if rr.Code != tc.wantStatus {
				t.Fatalf("delete status = %d, want %d (body: %s)", rr.Code, tc.wantStatus, rr.Body.String())
			}
		})
	}
}

// deleteAppHandler builds the panel mux behind the auth middleware with a
// user API key and one collector app, matching how the server mounts /panel.
func deleteAppHandler(t *testing.T) (http.Handler, *panelsvc.Service, *dbmanager.Manager, string) {
	t.Helper()

	panelDB := testutil.NewTestDB(t)
	authService := authsvc.New(panelDB, testutil.TestKeySecret(), bcrypt.MinCost)
	userService := usersvc.NewService(panelDB)
	admin, err := authService.Register(t.Context(), authsvc.RegisterRequest{Username: "admin", Password: "secret", IsAdmin: true})
	if err != nil {
		t.Fatalf("register admin: %v", err)
	}
	key, err := authService.GenerateUserAPIKey(t.Context(), domain.System{}, authsvc.GenerateUserAPIKeyRequest{UserID: admin.ID, Name: "delete"})
	if err != nil {
		t.Fatalf("generate user api key: %v", err)
	}

	mgr := testutil.NewTestDBManager(t)
	if _, err := mgr.CreateCollectorDB("cyberpass"); err != nil {
		t.Fatalf("create collector db: %v", err)
	}
	svc := panelsvc.New(mgr, nil, nil, userService, nil, nil, nil)

	var cfg types.CollectorConfig
	if err := cfg.AddApp("backend-staging", types.SourceSpec{
		Type:   "journalctl",
		Params: map[string]string{"unit": "backend-staging.service"},
	}, types.ParserSpec{
		Type:   "json",
		Params: map[string]string{"level_field": "level", "message_field": "msg", "timestamp_field": "time", "timestamp_format": "2006-01-02T15:04:05"},
	}); err != nil {
		t.Fatalf("add app: %v", err)
	}
	raw, err := json.Marshal(&cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := svc.SaveCollectorConfig(t.Context(), "cyberpass", string(raw)); err != nil {
		t.Fatalf("save config: %v", err)
	}

	panelMux := InitMux(svc, authService)
	root := http.NewServeMux()
	root.Handle("/panel/", http.StripPrefix("/panel", panelMux))
	return authmw.BuildAuthMiddleware(authService, userService)(root), svc, mgr, key.Plaintext
}

func deleteAppRequest(handler http.Handler, apiKey, collectorName, appName string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, "/panel/collectors/"+url.PathEscape(collectorName)+"/apps/"+url.PathEscape(appName), nil)
	req.Header.Set("X-API-Key", apiKey)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func containsApp(t *testing.T, raw, name string) bool {
	t.Helper()
	var cfg types.CollectorConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal config %q: %v", raw, err)
	}
	_, ok := cfg.GetApp(name)
	return ok
}
