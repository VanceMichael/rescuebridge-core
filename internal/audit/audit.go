package audit

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Event struct {
	ActorID    *int64
	Action     string
	ObjectType string
	ObjectID   string
	Result     string
	RequestID  string
	Metadata   json.RawMessage
	CreatedAt  time.Time
}

func New(actorID int64, action, objectType string, objectID int64, result, requestID string, metadata any, at time.Time) (Event, error) {
	var actor *int64
	if actorID > 0 {
		actor = &actorID
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return Event{}, fmt.Errorf("encode audit metadata: %w", err)
	}
	event := Event{ActorID: actor, Action: strings.TrimSpace(action), ObjectType: strings.TrimSpace(objectType), ObjectID: strconv.FormatInt(objectID, 10), Result: result, RequestID: requestID, Metadata: encoded, CreatedAt: at.UTC()}
	if err := event.Validate(); err != nil {
		return Event{}, err
	}
	return event, nil
}

func (e Event) Validate() error {
	if e.Action == "" || e.ObjectType == "" || e.ObjectID == "" || e.RequestID == "" {
		return fmt.Errorf("audit identity is incomplete")
	}
	switch e.Result {
	case "success", "rejected", "failure":
	default:
		return fmt.Errorf("invalid audit result %q", e.Result)
	}
	if !json.Valid(e.Metadata) {
		return fmt.Errorf("audit metadata is not json")
	}
	return nil
}
