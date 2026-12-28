package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dharshan2208/judex/internal/metrics"
	"github.com/prometheus/client_golang/prometheus"
)

func TestPrometheusMetricsBoundedCardinality(t *testing.T) {
	metrics.RequestDuration.Reset()

	mux := http.NewServeMux()
	mux.Handle("/judex/result/", PrometheusMetrics(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	for _, id := range []string{"job-1", "job-2", "job-3"} {
		req := httptest.NewRequest(http.MethodGet, "/judex/result/"+id, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
	}

	unmatchedReq := httptest.NewRequest(http.MethodGet, "/unknown/path/123", nil)
	unmatchedRec := httptest.NewRecorder()
	PrometheusMetrics(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})).ServeHTTP(unmatchedRec, unmatchedReq)

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}

	endpoints := make(map[string]uint64)
	for _, fam := range families {
		if fam.GetName() != "judex_request_duration_seconds" {
			continue
		}
		for _, m := range fam.GetMetric() {
			var ep string
			for _, lbl := range m.GetLabel() {
				if lbl.GetName() == "endpoint" {
					ep = lbl.GetValue()
				}
			}
			endpoints[ep] = m.GetHistogram().GetSampleCount()
		}
	}

	if endpoints["/judex/result/"] != 3 {
		t.Fatalf("expected 3 samples under /judex/result/, got endpoints=%v", endpoints)
	}
	if endpoints["unmatched"] != 1 {
		t.Fatalf("expected 1 sample under unmatched, got endpoints=%v", endpoints)
	}
	if len(endpoints) != 2 {
		t.Fatalf("expected bounded endpoint cardinality of 2, got %v", endpoints)
	}
}
