package post

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNext(t *testing.T) {
	ok := []struct {
		from Status
		ev   Event
		to   Status
	}{
		{Draft, EvSchedule, Scheduled},
		{Draft, EvEdit, Draft},
		{Draft, EvDelete, ""},
		{Scheduled, EvUnschedule, Draft},
		{Scheduled, EvEdit, Scheduled},
		{Scheduled, EvSchedule, Scheduled},
		{Scheduled, EvClaim, Notifying},
		{Notifying, EvNotifyOK, Notified},
		{Notifying, EvRetryLater, Scheduled},
		{Notifying, EvFail, Failed},
		{Failed, EvManualRetry, Scheduled},
		{Notified, EvMarkPosted, Posted},
	}
	for _, c := range ok {
		got, err := Next(c.from, c.ev)
		require.NoError(t, err, "%s+%s", c.from, c.ev)
		require.Equal(t, c.to, got, "%s+%s", c.from, c.ev)
	}

	allStatuses := []Status{Draft, Scheduled, Notifying, Notified, Posted, Failed}
	allEvents := []Event{EvSchedule, EvUnschedule, EvEdit, EvClaim, EvNotifyOK, EvRetryLater, EvFail, EvManualRetry, EvMarkPosted, EvDelete}
	allowed := map[[2]string]bool{}
	for _, c := range ok {
		allowed[[2]string{string(c.from), string(c.ev)}] = true
	}
	for _, s := range allStatuses {
		for _, e := range allEvents {
			if allowed[[2]string{string(s), string(e)}] {
				continue
			}
			_, err := Next(s, e)
			require.ErrorIs(t, err, ErrInvalidTransition, "%s+%s", s, e)
		}
	}
}

func TestNextUnknownStatus(t *testing.T) {
	_, err := Next(Status("bogus"), EvSchedule)
	require.ErrorIs(t, err, ErrInvalidTransition)
}
