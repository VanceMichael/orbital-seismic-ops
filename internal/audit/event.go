package audit

import (
	"encoding/json"
	"fmt"
	"time"
)

type Event struct {
	ID         string          `json:"id"`
	RequestID  string          `json:"request_id"`
	ActorID    string          `json:"actor_id"`
	SiteID     string          `json:"site_id"`
	ObjectType string          `json:"object_type"`
	ObjectID   string          `json:"object_id"`
	Action     string          `json:"action"`
	Result     string          `json:"result"`
	Metadata   json.RawMessage `json:"metadata"`
	CreatedAt  time.Time       `json:"created_at"`
}

func New(requestID, actorID, siteID, objectType, objectID, action, result string, metadata any, now time.Time) (Event, error) {
	if requestID == "" || actorID == "" || siteID == "" || objectType == "" || objectID == "" || action == "" || result == "" {
		return Event{}, fmt.Errorf("audit identity fields are required")
	}
	payload, err := json.Marshal(metadata)
	if err != nil {
		return Event{}, fmt.Errorf("marshal audit metadata: %w", err)
	}
	return Event{RequestID: requestID, ActorID: actorID, SiteID: siteID, ObjectType: objectType, ObjectID: objectID, Action: action, Result: result, Metadata: payload, CreatedAt: now.UTC()}, nil
}
