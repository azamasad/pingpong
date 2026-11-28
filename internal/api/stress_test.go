package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/azamasad/pingpong/internal/fakeollama"
)

func TestStressFinishesJobsOnMane(t *testing.T) {
	fast := &fakeollama.Server{
		Models: []string{"llama3.1:8b"},
		ChatSteps: []fakeollama.Step{
			{Content: "ok"},
			{Done: &fakeollama.DoneStats{EvalCount: 4, PromptEvalCount: 8}},
		},
	}
	heavy := &fakeollama.Server{Models: []string{"qwen2.5:14b"}}
	fTs := fakeollama.NewHTTPTestServer(fast)
	hTs := fakeollama.NewHTTPTestServer(heavy)
	defer fTs.Close()
	defer hTs.Close()
	ts := newHarnessJobs(t, hTs.URL, fTs.URL)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/stress", strings.NewReader(`{"target":"mane","seconds":2}`))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("start %d", res.StatusCode)
	}

	deadline := time.Now().Add(8 * time.Second)
	var done float64
	for time.Now().Before(deadline) {
		greq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/stress", nil)
		greq.Host = "localhost"
		gres, err := http.DefaultClient.Do(greq)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		_ = json.NewDecoder(gres.Body).Decode(&body)
		gres.Body.Close()
		if machines, ok := body["machines"].(map[string]any); ok {
			if mane, ok := machines["mane"].(map[string]any); ok {
				done, _ = mane["done"].(float64)
			}
		}
		if done >= 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if done < 1 {
		t.Fatalf("expected a finished mane job, got %v", done)
	}

	sreq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/stress", nil)
	sreq.Host = "localhost"
	sres, err := http.DefaultClient.Do(sreq)
	if err != nil {
		t.Fatal(err)
	}
	sres.Body.Close()

	deadline = time.Now().Add(3 * time.Second)
	var running bool
	for time.Now().Before(deadline) {
		greq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/stress", nil)
		greq.Host = "localhost"
		gres, err := http.DefaultClient.Do(greq)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		_ = json.NewDecoder(gres.Body).Decode(&body)
		gres.Body.Close()
		running, _ = body["running"].(bool)
		if !running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if running {
		t.Fatal("still running after stop")
	}
}

func TestStressSecondsCap(t *testing.T) {
	fast := &fakeollama.Server{
		Models: []string{"llama3.1:8b"},
		ChatSteps: []fakeollama.Step{
			{Content: "ok"},
			{Done: &fakeollama.DoneStats{EvalCount: 4, PromptEvalCount: 8}},
		},
	}
	heavy := &fakeollama.Server{Models: []string{"qwen2.5:14b"}}
	fTs := fakeollama.NewHTTPTestServer(fast)
	hTs := fakeollama.NewHTTPTestServer(heavy)
	defer fTs.Close()
	defer hTs.Close()
	ts := newHarnessJobs(t, hTs.URL, fTs.URL)
	defer ts.Close()

	pageReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/", nil)
	pageReq.Host = "localhost"
	pageRes, err := http.DefaultClient.Do(pageReq)
	if err != nil {
		t.Fatal(err)
	}
	pageBody, _ := io.ReadAll(pageRes.Body)
	pageRes.Body.Close()
	if pageRes.StatusCode != http.StatusOK {
		t.Fatalf("page %d", pageRes.StatusCode)
	}
	page := string(pageBody)
	for _, want := range []string{
		`value="3600">1 hour`,
		`value="7200">2 hours`,
		`value="14400">4 hours`,
		`value="21600">6 hours`,
		`value="28800">8 hours`,
		`value="43200">12 hours`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %s", want)
		}
	}

	for _, seconds := range []int{0, 43201} {
		code, msg := postStress(t, ts.URL, seconds)
		if code != http.StatusBadRequest {
			t.Errorf("seconds %d: status %d, want 400", seconds, code)
		}
		if msg != "seconds must be from 1 to 43200" {
			t.Errorf("seconds %d: message %q", seconds, msg)
		}
	}

	code, body := postStressBody(t, ts.URL, 43200)
	if code != http.StatusAccepted {
		t.Fatalf("12 hours: status %d", code)
	}
	if running, _ := body["running"].(bool); !running {
		t.Fatal("12 hour run did not start")
	}
	remaining, _ := body["remaining_seconds"].(float64)
	if remaining < 43190 || remaining > 43200 {
		t.Fatalf("remaining_seconds %v, want about 43200", remaining)
	}

	stopReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/stress", nil)
	stopReq.Host = "localhost"
	stopRes, err := http.DefaultClient.Do(stopReq)
	if err != nil {
		t.Fatal(err)
	}
	stopRes.Body.Close()

	deadline := time.Now().Add(3 * time.Second)
	var running bool
	for time.Now().Before(deadline) {
		greq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/stress", nil)
		greq.Host = "localhost"
		gres, err := http.DefaultClient.Do(greq)
		if err != nil {
			t.Fatal(err)
		}
		var snap map[string]any
		_ = json.NewDecoder(gres.Body).Decode(&snap)
		gres.Body.Close()
		running, _ = snap["running"].(bool)
		if !running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if running {
		t.Fatal("still running after stop")
	}
}

func postStress(t *testing.T, base string, seconds int) (int, string) {
	t.Helper()
	code, body := postStressBody(t, base, seconds)
	errObj, _ := body["error"].(map[string]any)
	msg, _ := errObj["message"].(string)
	return code, msg
}

func postStressBody(t *testing.T, base string, seconds int) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/stress", strings.NewReader(fmt.Sprintf(`{"target":"mane","seconds":%d}`, seconds)))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body
}
