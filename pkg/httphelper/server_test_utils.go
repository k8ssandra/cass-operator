package httphelper

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"time"
)

var featuresReply = `{
	"cassandra_version": "4.0.1",
	"features": [
		"async_sstable_tasks",
		"rebuild",
		"async_upgrade_sstable_task",
		"async_move_task",
		"async_gc_task",
		"async_flush_task",
		"async_scrub_task",
		"async_compaction_task",
		"reload_internode_truststore"
	]
	}`

var jobDetailsCompleted = `{"submit_time":"1638545895255","end_time":"1638545895255","id":"%s","type":"Cleanup","status":"COMPLETED"}`

var jobDetailsFailed = `{"submit_time":"1638545895255","end_time":"1638545895255","id":"%s","type":"Cleanup","status":"ERROR","error":"any error"}`

func mgmtApiListener() (net.Listener, error) {
	mgmtApiListener, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		return nil, err
	}

	return mgmtApiListener, nil
}

type CallDetails struct {
	URLCounts map[string]int
	Payloads  [][]byte
}

func NewCallDetails() *CallDetails {
	return &CallDetails{
		URLCounts: make(map[string]int),
		Payloads:  make([][]byte, 0),
	}
}

func (c *CallDetails) incr(endpoint string) {
	if currentCount, found := c.URLCounts[endpoint]; !found {
		c.URLCounts[endpoint] = 1
	} else {
		c.URLCounts[endpoint] = currentCount + 1
	}
}

func FakeExecutorServerWithDetails(callDetails *CallDetails) (*httptest.Server, error) {
	jobId := 0

	return FakeMgmtApiServer(callDetails, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
		}

		switch {
		case r.Method == http.MethodGet && r.RequestURI == "/api/v0/metadata/versions/features":
			w.WriteHeader(http.StatusOK)
			_, err = w.Write([]byte(featuresReply))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0/ops/executor/job":
			w.WriteHeader(http.StatusOK)
			jobId := query.Get("job_id")
			_, err = fmt.Fprintf(w, jobDetailsCompleted, jobId)
		case r.Method == http.MethodPost &&
			(r.URL.Path == "/api/v1/ops/keyspace/cleanup" ||
				r.URL.Path == "/api/v1/ops/node/rebuild" ||
				r.URL.Path == "/api/v1/ops/tables/sstables/upgrade" ||
				r.URL.Path == "/api/v0/ops/node/move" ||
				r.URL.Path == "/api/v0/ops/node/drain" ||
				r.URL.Path == "/api/v1/ops/tables/compact" ||
				r.URL.Path == "/api/v1/ops/tables/scrub" ||
				r.URL.Path == "/api/v1/ops/tables/flush" ||
				r.URL.Path == "/api/v1/ops/tables/garbagecollect"):
			w.WriteHeader(http.StatusOK)
			// Write jobId
			jobId++
			_, err = w.Write([]byte(strconv.Itoa(jobId)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}

		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

func FakeExecutorServerWithDetailsFails(callDetails *CallDetails) (*httptest.Server, error) {
	jobId := 0

	return FakeMgmtApiServer(callDetails, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
		}

		switch {
		case r.Method == http.MethodGet && r.RequestURI == "/api/v0/metadata/versions/features":
			w.WriteHeader(http.StatusOK)
			_, err = w.Write([]byte(featuresReply))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0/ops/executor/job":
			w.WriteHeader(http.StatusOK)
			jobId := query.Get("job_id")
			_, err = fmt.Fprintf(w, jobDetailsFailed, jobId)
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v1/ops/keyspace/cleanup" || r.URL.Path == "/api/v1/ops/node/rebuild" || r.URL.Path == "/api/v1/ops/tables/sstables/upgrade" || r.URL.Path == "/api/v0/ops/node/move"):
			w.WriteHeader(http.StatusOK)
			// Write jobId
			jobId++
			_, err = w.Write([]byte(strconv.Itoa(jobId)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

func FakeServerWithSyncFeaturesEndpoint(callDetails *CallDetails) (*httptest.Server, error) {
	return FakeMgmtApiServer(callDetails, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
		}
		switch {
		case r.Method == http.MethodGet && r.RequestURI == "/api/v0/metadata/versions/features":
			w.WriteHeader(http.StatusOK)
			_, err = w.Write([]byte(featuresReply))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v0/ops/node/encryption/internode/truststore/reload":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

func FakeServerWithoutFeaturesEndpoint(callDetails *CallDetails, maxFailCount int) (*httptest.Server, error) {
	currentFailCount := 0

	return FakeMgmtApiServer(callDetails, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate some delay
		select {
		case <-time.After(100 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		switch {
		case r.Method == http.MethodPost && (r.URL.Path == "/api/v0/ops/keyspace/cleanup" || r.URL.Path == "/api/v0/ops/tables/sstables/upgrade" || r.URL.Path == "/api/v0/ops/node/drain" || r.URL.Path == "/api/v0/ops/tables/flush" || r.URL.Path == "/api/v0/ops/tables/garbagecollect" || r.URL.Path == "/api/v0/ops/tables/compact"):
			if currentFailCount < maxFailCount {
				currentFailCount++
				w.WriteHeader(http.StatusInternalServerError)
			} else {
				currentFailCount = 0
				w.WriteHeader(http.StatusOK)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v0/ops/node/encryption/internode/truststore/reload":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// FakeExecutorServerWithRetry returns failCount for the first N calls, then success and then fails again for N times (repeating)
func FakeExecutorServerWithRetry(callDetails *CallDetails, failCount int) (*httptest.Server, error) {
	jobId := 0
	currentFailCount := 0

	return FakeMgmtApiServer(callDetails, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
		}

		switch {
		case r.Method == http.MethodGet && r.RequestURI == "/api/v0/metadata/versions/features":
			w.WriteHeader(http.StatusOK)
			_, err = w.Write([]byte(featuresReply))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0/ops/executor/job":
			w.WriteHeader(http.StatusOK)
			jobId := query.Get("job_id")
			if currentFailCount < failCount {
				currentFailCount++
				_, err = fmt.Fprintf(w, jobDetailsFailed, jobId)
			} else {
				currentFailCount = 0
				_, err = fmt.Fprintf(w, jobDetailsCompleted, jobId)
			}
		case r.Method == http.MethodPost &&
			(r.URL.Path == "/api/v1/ops/keyspace/cleanup" ||
				r.URL.Path == "/api/v1/ops/node/rebuild" ||
				r.URL.Path == "/api/v1/ops/tables/sstables/upgrade" ||
				r.URL.Path == "/api/v0/ops/node/move" ||
				r.URL.Path == "/api/v1/ops/tables/compact" ||
				r.URL.Path == "/api/v1/ops/tables/scrub" ||
				r.URL.Path == "/api/v1/ops/tables/flush" ||
				r.URL.Path == "/api/v1/ops/tables/garbagecollect"):
			w.WriteHeader(http.StatusOK)
			// Write jobId
			jobId++
			_, err = w.Write([]byte(strconv.Itoa(jobId)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}

		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

func FakeMgmtApiServer(callDetails *CallDetails, handlerFunc http.HandlerFunc) (*httptest.Server, error) {
	mgmtApiListener, err := mgmtApiListener()
	if err != nil {
		return nil, err
	}
	callerFunc := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if callDetails != nil {
			callDetails.incr(r.URL.Path)

			if r.ContentLength > 0 {
				payload, err := io.ReadAll(r.Body)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				callDetails.Payloads = append(callDetails.Payloads, payload)
			}
		}
		handlerFunc(w, r)
	})
	managementMockServer := httptest.NewUnstartedServer(callerFunc)
	if err := managementMockServer.Listener.Close(); err != nil {
		return nil, err
	}
	managementMockServer.Listener = mgmtApiListener

	return managementMockServer, nil
}
