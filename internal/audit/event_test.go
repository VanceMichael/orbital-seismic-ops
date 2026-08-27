package audit

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNewBuildsUTCEvent(t *testing.T) {
	local := time.FixedZone("launch-site", 8*60*60)
	now := time.Date(2026, 8, 26, 15, 20, 0, 0, local)
	event, err := New(
		"request-1",
		"actor-1",
		"site-1",
		"monitoring_run",
		"run-1",
		"claim",
		"accepted",
		map[string]any{"owner": "worker-7", "version": 3},
		now,
	)
	if err != nil {
		t.Fatalf("new event: %v", err)
	}
	if event.RequestID != "request-1" || event.ActorID != "actor-1" || event.SiteID != "site-1" {
		t.Fatalf("identity not retained: %+v", event)
	}
	if event.ObjectType != "monitoring_run" || event.ObjectID != "run-1" {
		t.Fatalf("object identity not retained: %+v", event)
	}
	if event.Action != "claim" || event.Result != "accepted" {
		t.Fatalf("outcome not retained: %+v", event)
	}
	if event.CreatedAt.Location() != time.UTC || !event.CreatedAt.Equal(now) {
		t.Fatalf("created time not normalized: %s", event.CreatedAt)
	}
	var metadata map[string]any
	if err := json.Unmarshal(event.Metadata, &metadata); err != nil {
		t.Fatalf("metadata is not JSON: %v", err)
	}
	if metadata["owner"] != "worker-7" || metadata["version"] != float64(3) {
		t.Fatalf("unexpected metadata: %#v", metadata)
	}
}

func TestNewAcceptsNilMetadata(t *testing.T) {
	event, err := New("request", "actor", "site", "campaign", "campaign-1", "create", "accepted", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if string(event.Metadata) != "null" {
		t.Fatalf("nil metadata encoded as %s", event.Metadata)
	}
}

func TestNewRequiresEveryIdentityField(t *testing.T) {
	fields := []struct {
		name  string
		index int
	}{
		{name: "request ID", index: 0},
		{name: "actor ID", index: 1},
		{name: "site ID", index: 2},
		{name: "object type", index: 3},
		{name: "object ID", index: 4},
		{name: "action", index: 5},
		{name: "result", index: 6},
	}
	for _, test := range fields {
		t.Run(test.name, func(t *testing.T) {
			values := []string{"request", "actor", "site", "campaign", "campaign-1", "create", "accepted"}
			values[test.index] = ""
			_, err := New(values[0], values[1], values[2], values[3], values[4], values[5], values[6], map[string]string{}, time.Now())
			if err == nil || !strings.Contains(err.Error(), "identity fields") {
				t.Fatalf("expected identity error, got %v", err)
			}
		})
	}
}

func TestNewReportsMetadataEncodingFailure(t *testing.T) {
	_, err := New("request", "actor", "site", "campaign", "campaign-1", "create", "accepted", make(chan int), time.Now())
	if err == nil || !strings.Contains(err.Error(), "marshal audit metadata") {
		t.Fatalf("expected marshal failure, got %v", err)
	}
}
