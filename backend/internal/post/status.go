package post

import (
	"errors"
	"fmt"
)

type Status string

const (
	Draft     Status = "draft"
	Scheduled Status = "scheduled"
	Notifying Status = "notifying"
	Notified  Status = "notified"
	Posted    Status = "posted"
	Failed    Status = "failed"
)

type Event string

const (
	EvSchedule    Event = "schedule"
	EvUnschedule  Event = "unschedule"
	EvEdit        Event = "edit"
	EvClaim       Event = "claim"
	EvNotifyOK    Event = "notify_ok"
	EvRetryLater  Event = "retry_later"
	EvFail        Event = "fail"
	EvManualRetry Event = "manual_retry"
	EvMarkPosted  Event = "mark_posted"
	EvDelete      Event = "delete"
)

var ErrInvalidTransition = errors.New("invalid status transition")

// deleted is the target of EvDelete: the post stops existing.
const deleted Status = ""

var transitions = map[Status]map[Event]Status{
	Draft: {
		EvSchedule: Scheduled,
		EvEdit:     Draft,
		EvDelete:   deleted,
	},
	Scheduled: {
		EvUnschedule: Draft,
		EvEdit:       Scheduled,
		EvSchedule:   Scheduled,
		EvClaim:      Notifying,
	},
	Notifying: {
		EvNotifyOK:   Notified,
		EvRetryLater: Scheduled,
		EvFail:       Failed,
	},
	Notified: {
		EvMarkPosted: Posted,
	},
	Failed: {
		EvManualRetry: Scheduled,
	},
}

func Next(from Status, ev Event) (Status, error) {
	to, ok := transitions[from][ev]
	if !ok {
		return "", fmt.Errorf("%w: %s on %s", ErrInvalidTransition, ev, from)
	}
	return to, nil
}
