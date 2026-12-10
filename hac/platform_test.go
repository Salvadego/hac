package hac

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// addConfigEndpoints makes fake answer configstore and configdelete like HAC.
func addConfigEndpoints(fake *fakeHAC) map[string]string {
	var mutex sync.Mutex
	properties := map[string]string{}
	fake.mux.HandleFunc("/platform/configstore", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := fake.csrfFor(r); !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		_ = r.ParseForm()
		mutex.Lock()
		defer mutex.Unlock()
		action := "update"
		if _, ok := properties[r.Form.Get("key")]; !ok {
			action = "create"
		}
		properties[r.Form.Get("key")] = r.Form.Get("val")
		fmt.Fprintf(w, `{"action":%q,"hasEdited":false}`, action)
	})
	fake.mux.HandleFunc("/platform/configdelete", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := fake.csrfFor(r); !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		_ = r.ParseForm()
		mutex.Lock()
		defer mutex.Unlock()
		if _, ok := properties[r.Form.Get("key")]; !ok {
			http.Error(w, "<title>HTTP Status 400 – Bad Request</title>", http.StatusBadRequest)
			return
		}
		delete(properties, r.Form.Get("key"))
		fmt.Fprint(w, "OK\n")
	})
	return properties
}

func TestPropertySetUpdateDelete(t *testing.T) {
	fake := newFakeHAC(t)
	properties := addConfigEndpoints(fake)
	client := newTestClient(fake, nil, "nimda")
	ctx := context.Background()

	created, err := client.Properties.Set(ctx, "my.key", "one")
	if err != nil || !created {
		t.Fatalf("first set: created=%v err=%v", created, err)
	}
	created, err = client.Properties.Set(ctx, "my.key", "two")
	if err != nil || created {
		t.Fatalf("second set: created=%v err=%v", created, err)
	}
	if properties["my.key"] != "two" {
		t.Fatalf("server holds %q", properties["my.key"])
	}
	if err := client.Properties.Delete(ctx, "my.key"); err != nil {
		t.Fatal(err)
	}
	err = client.Properties.Delete(ctx, "my.key")
	if err == nil || !strings.Contains(err.Error(), "no such property") {
		t.Fatalf("deleting a missing key: %v", err)
	}
}

func TestInvalidArgumentsNeverReachTheServer(t *testing.T) {
	fake := newFakeHAC(t)
	client := newTestClient(fake, nil, "nimda")
	ctx := context.Background()
	offset := int64(-1)

	checks := map[string]error{}
	_, checks["key with space"] = client.Properties.Set(ctx, "my key", "v")
	_, checks["empty key"] = client.Properties.Set(ctx, "", "v")
	_, checks["huge key"] = client.Properties.Set(ctx, strings.Repeat("k", propertyKeySizeMax+1), "v")
	_, checks["huge value"] = client.Properties.Set(ctx, "k", strings.Repeat("v",
		propertyValueSizeMax+1))
	checks["delete with tab"] = client.Properties.Delete(ctx, "a\tb")
	_, checks["no keys"] = client.Properties.Get(ctx)
	_, checks["bad regex"] = client.Properties.List(ctx, PropertyQuery{Regex: "("})
	_, checks["negative limit"] = client.TypeSystem.List(ctx, TypeQuery{Limit: -1})
	_, checks["limit too big"] = client.CronJobs.List(ctx, CronJobQuery{Limit: listLimitMax + 1})
	_, checks["empty type"] = client.TypeSystem.Get(ctx, "")
	checks["empty cronjob"] = client.CronJobs.Run(ctx, "")
	_, checks["zero lines"] = client.CronJobs.Logs(ctx, "job", 0)
	_, checks["too many lines"] = client.Log.Tail(ctx, LogTailRequest{Lines: tailLinesMax + 1})
	_, checks["negative offset"] = client.Log.Tail(ctx, LogTailRequest{Lines: 1, Offset: &offset})
	_, checks["pk not a number"] = client.Items.Get(ctx, "8796' or 1=1")

	for name, err := range checks {
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if count := fake.loginCount.Load(); count != 0 {
		t.Fatalf("invalid arguments reached the server (%d logins)", count)
	}
}

func TestCronJobRunAndAbortCommit(t *testing.T) {
	fake := newFakeHAC(t)
	fake.scriptResult = `{"code":"job","started":true}`
	client := newTestClient(fake, nil, "nimda")

	if err := client.CronJobs.Run(context.Background(), "job"); err != nil {
		t.Fatal(err)
	}
	if fake.lastCommit != "true" {
		t.Fatalf("cronjob run must commit, commit=%q", fake.lastCommit)
	}
	if !strings.Contains(fake.lastScript, "performCronJob") {
		t.Fatal("cronjob run did not send the cronjob_run template")
	}
	if params := decodeRenderedParams(t, fake.lastScript); params["code"] != "job" {
		t.Fatalf("params = %v", params)
	}
}

func TestListLimitDefaultsAndTailOffsetAreSent(t *testing.T) {
	fake := newFakeHAC(t)
	fake.scriptResult = `{"types":[{"code":"Product","kind":"ComposedType",` +
		`"supertype":"GenericItem","abstract":false}],"truncated":true}`
	client := newTestClient(fake, nil, "nimda")
	ctx := context.Background()

	list, err := client.TypeSystem.List(ctx, TypeQuery{Prefix: "Pro"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Types) != 1 || list.Types[0].Supertype != "GenericItem" || !list.Truncated {
		t.Fatalf("decoded %+v", list)
	}
	if limit := decodeRenderedParams(t, fake.lastScript)["limit"]; limit != float64(listLimitDefault) {
		t.Fatalf("limit sent = %v", limit)
	}

	fake.scriptResult = `{"file":"tomcat/console.log","size":10,"offset":10,"lines":["a"],` +
		`"reset":false,"more":false}`
	offset := int64(7)
	tail, err := client.Log.Tail(ctx, LogTailRequest{Lines: 5, Offset: &offset})
	if err != nil {
		t.Fatal(err)
	}
	if tail.Offset != 10 || len(tail.Lines) != 1 {
		t.Fatalf("decoded %+v", tail)
	}
	if sent := decodeRenderedParams(t, fake.lastScript)["offset"]; sent != float64(7) {
		t.Fatalf("offset sent = %v", sent)
	}
	if fake.lastCommit != "false" {
		t.Fatalf("reads must not commit, commit=%q", fake.lastCommit)
	}
}

func TestLogCaptureValidatesAndSendsParams(t *testing.T) {
	fake := newFakeHAC(t)
	client := newTestClient(fake, nil, "nimda")
	ctx := context.Background()

	for name, req := range map[string]LogCaptureRequest{
		"zero max":        {Max: 0},
		"too many":        {Max: captureEventsPerReadMax + 1},
		"negative cursor": {Max: 1, Cursors: map[string]int64{"api-0": -1}},
		"short ttl":       {Max: 1, TTL: time.Second},
		"tiny buffer":     {Max: 1, BufferChars: 10},
	} {
		if _, err := client.Log.Capture(ctx, req); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if count := fake.loginCount.Load(); count != 0 {
		t.Fatalf("invalid requests reached the server (%d logins)", count)
	}

	fake.scriptResult = `{"node":1,"host":"api-0","started":false,"events":[{"seq":8,` +
		`"time":"2026-12-09T10:00:00Z","level":"WARN","logger":"x","thread":"t","message":"m"}],` +
		`"first":1,"last":9,"next":8,"dropped":0,"more":true,"ttlSeconds":900}`
	capture, err := client.Log.Capture(ctx, LogCaptureRequest{
		Cursors: map[string]int64{"api-0": 7}, Max: 1})
	if err != nil {
		t.Fatal(err)
	}
	if capture.Host != "api-0" || len(capture.Events) != 1 || !capture.More || capture.Next != 8 {
		t.Fatalf("decoded %+v", capture)
	}
	params := decodeRenderedParams(t, fake.lastScript)
	cursors, _ := params["cursors"].(map[string]any)
	if cursors["api-0"] != float64(7) || params["ttlSeconds"] != float64(900) ||
		params["hideOwn"] != true {
		t.Fatalf("params sent = %v", params)
	}
	if fake.lastCommit != "false" {
		t.Fatalf("capture reads must not commit, commit=%q", fake.lastCommit)
	}
}
