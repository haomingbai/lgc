package judge

import (
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

const fullRecordBody = `{
  "instance": "main",
  "template": "record.show",
  "status": 200,
  "data": {
    "record": {
      "id": 123456789,
      "status": 12,
      "language": 34,
      "enableO2": true,
      "detail": {
        "compileResult": {"success": true, "message": "ok", "opt2": false},
        "judgeResult": {
          "finishedCaseCount": 10,
          "status": 12,
          "time": 15,
          "memory": 2048,
          "score": 100,
          "subtasks": [{"id": 1, "score": 100}]
        }
      }
    }
  }
}`

func TestParseRecordFull(t *testing.T) {
	record, err := parseRecord([]byte(fullRecordBody), "123456789")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if record.RID != "123456789" {
		t.Fatalf("RID = %q", record.RID)
	}
	if record.Status.ID != 12 {
		t.Fatalf("status = %d", record.Status.ID)
	}
	if record.LanguageID != domain.LanguageID(34) {
		t.Fatalf("language = %d", record.LanguageID)
	}
	if !record.EnableO2 {
		t.Fatal("enableO2 should be true")
	}
	if !record.Compile.Success || record.Compile.Message != "ok" || record.Compile.O2 {
		t.Fatalf("compile = %+v", record.Compile)
	}
	if record.Judge.FinishedCaseCount != 10 || record.Judge.Score != 100 ||
		record.Judge.Time != 15 || record.Judge.Memory != 2048 ||
		record.Judge.Status != 12 {
		t.Fatalf("judge = %+v", record.Judge)
	}
	if len(record.Judge.Subtasks) != 1 {
		t.Fatalf("subtasks = %+v", record.Judge.Subtasks)
	}
	if record.ReceivedAt.IsZero() {
		t.Fatal("ReceivedAt should be set")
	}
}

func TestParseRecordPendingDoesNotImplyVerdict(t *testing.T) {
	body := `{"status":200,"data":{"record":{"status":0,"detail":{"compileResult":{"success":false,"message":""}}}}}`
	record, err := parseRecord([]byte(body), "1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if record.Status.ID != 0 {
		t.Fatalf("status = %d", record.Status.ID)
	}
	if record.Status.Terminal {
		t.Fatal("parser must not classify termination")
	}
	if record.Compile.Success {
		t.Fatal("compile success should remain false")
	}
}

func TestParseRecordRejectsMalformed(t *testing.T) {
	tests := []struct {
		name string
		body string
		rid  string
	}{
		{name: "empty", body: "", rid: "1"},
		{name: "html", body: "<html></html>", rid: "1"},
		{name: "missing data", body: `{"status":200}`, rid: "1"},
		{name: "missing status", body: `{"status":200,"data":{"record":{}}}`, rid: "1"},
		{name: "envelope status", body: `{"status":404,"data":{"record":{"status":0}}}`, rid: "1"},
		{name: "error template", body: `{"template":"error","status":200,"data":{"record":{"status":0}}}`, rid: "1"},
		{name: "id mismatch", body: `{"status":200,"data":{"record":{"id":2,"status":0}}}`, rid: "1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseRecord([]byte(test.body), test.rid); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestExpandRecordRoute(t *testing.T) {
	route, err := expandRecordRoute("/record/{id}", "123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if route != "/record/123" {
		t.Fatalf("route = %q", route)
	}
	route, err = expandRecordRoute("/record/{rid}", "a/b")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if route != "/record/a%2Fb" {
		t.Fatalf("escaped route = %q", route)
	}
	if _, err := expandRecordRoute("", "1"); err == nil {
		t.Fatal("expected error for empty route")
	}
	if _, err := expandRecordRoute("https://example.com/record/{id}", "1"); err == nil {
		t.Fatal("expected error for absolute route")
	}
}

func TestBackoffHelpers(t *testing.T) {
	if got := nextDelay(100*time.Millisecond, time.Second); got != 200*time.Millisecond {
		t.Fatalf("nextDelay = %v", got)
	}
	if got := nextDelay(800*time.Millisecond, time.Second); got != time.Second {
		t.Fatalf("nextDelay cap = %v", got)
	}
	if got := nextDelay(time.Second, time.Second); got != time.Second {
		t.Fatalf("nextDelay ceiling = %v", got)
	}
	delay := 200 * time.Millisecond
	for i := 0; i < 100; i++ {
		got := jitterDuration(delay)
		if got < delay/2 || got > delay {
			t.Fatalf("jitter %v outside [%v, %v]", got, delay/2, delay)
		}
	}
}

func TestParseRecordTopLevelAggregates(t *testing.T) {
	body := `{"status":200,"data":{"record":{"status":12,"language":27,` +
		`"enableO2":true,"score":100,"time":40,"memory":1064,` +
		`"detail":{"judgeResult":{"finishedCaseCount":10,"score":0,` +
		`"time":0,"memory":0}}}}}`
	record, err := parseRecord([]byte(body), "123456789")
	if err != nil {
		t.Fatalf("parseRecord: %v", err)
	}
	if record.Judge.Score != 100 || record.Judge.Time != 40 || record.Judge.Memory != 1064 {
		t.Fatalf("judge = %+v", record.Judge)
	}
	if record.Judge.FinishedCaseCount != 10 {
		t.Fatalf("finished cases = %d", record.Judge.FinishedCaseCount)
	}
}
