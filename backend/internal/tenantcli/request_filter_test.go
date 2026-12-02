package tenantcli

import (
	"testing"
	"time"
)

func TestTenantRequestLogFiltersAndMeasuredStats(t *testing.T) {
	s := openTest(t)
	now := time.Now().UTC()
	rows := []RequestLog{
		{ID: "filter-1", At: now.Add(-2 * time.Minute).Format(time.RFC3339Nano), UserID: "customer-a", KeyID: "key-a", Method: "POST", Path: "/v1/tenant/default/:kind/:action", Status: 202, DurationMS: 100, JobID: "task-a"},
		{ID: "filter-2", At: now.Add(-time.Minute).Format(time.RFC3339Nano), UserID: "customer-a", KeyID: "key-a", Method: "POST", Path: "/v1/tenant/default/:kind/:action", Status: 403, DurationMS: 40, ErrorCode: "http_403"},
		{ID: "filter-3", At: now.Format(time.RFC3339Nano), UserID: "customer-b", KeyID: "key-b", Method: "POST", Path: "/v1/tenant/default/:kind/:action", Status: 500, DurationMS: 60, ErrorCode: "http_500"},
	}
	for _, entry := range rows {
		if err := s.RecordRequest(entry); err != nil {
			t.Fatal(err)
		}
	}
	got, total, err := s.FilterRequestLogs(RequestLogFilter{UserID: "customer-a", ErrorsOnly: true, Limit: 10})
	if err != nil || total != 1 || len(got) != 1 || got[0].ID != "filter-2" {
		t.Fatalf("filter error %+v %d %v", got, total, err)
	}
	got, total, err = s.FilterRequestLogs(RequestLogFilter{Status: 202, Limit: 10})
	if err != nil || total != 1 || got[0].ID != "filter-1" {
		t.Fatalf("http status filter %+v %d %v", got, total, err)
	}
	got, total, err = s.FilterRequestLogs(RequestLogFilter{Limit: 1, Offset: 1})
	if err != nil || total != 3 || len(got) != 1 || got[0].ID != "filter-2" {
		t.Fatalf("paging %+v %d %v", got, total, err)
	}
	stats, err := s.Stats(time.Time{}, time.Time{})
	if err != nil || stats.RequestLogCount != 3 || stats.RequestSuccessful != 1 || stats.RequestRejected != 1 || stats.RequestErrors != 1 || stats.AverageLatencyMS != 200.0/3.0 || stats.RequestSuccessRate != 100.0/3.0 {
		t.Fatalf("stats mismatch %+v %v", stats, err)
	}
	stats, err = s.Stats(now.Add(-90*time.Second), now.Add(time.Second))
	if err != nil || stats.RequestLogCount != 2 || stats.RequestSuccessful != 0 {
		t.Fatalf("date stats mismatch %+v %v", stats, err)
	}
}
