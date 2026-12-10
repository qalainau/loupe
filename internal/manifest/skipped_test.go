package manifest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchReadsSkippedRoutes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"1","framework":"filament","routes":[{"name":"dashboard","path":"/admin"}],"skipped_routes":[{"path":"/admin/flow/{instance}","reason":"route parameter {instance} has no sample value"}]}`))
	}))
	defer srv.Close()
	m, err := Fetch(context.Background(), srv.URL, "", nil, nil)
	if err != nil || m == nil {
		t.Fatalf("%v %v", m, err)
	}
	if len(m.SkippedRoutes) != 1 || m.SkippedRoutes[0].Path != "/admin/flow/{instance}" || m.SkippedRoutes[0].Reason == "" {
		t.Fatalf("%+v", m.SkippedRoutes)
	}
}
