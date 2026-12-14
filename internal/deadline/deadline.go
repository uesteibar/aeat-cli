// Package deadline computes when a notification that is not opened counts
// as rejected, by Ley 39/2015, article 43.2: "se entenderá rechazada cuando
// hayan transcurrido diez días naturales desde la puesta a disposición de la
// notificación sin que se acceda a su contenido."
//
// The rule implemented, recorded in docs/aeat-contract.md: the 10 calendar
// days run from the day after the notification was made available, in the
// time of Madrid. The 10th of those days is the last day to open it. From
// midnight at the end of that day the notification counts as rejected.
package deadline

import (
	"time"

	"github.com/uesteibar/aeat-cli/internal/soap"
)

// PeriodDays is the period of article 43.2: ten calendar days.
const PeriodDays = 10

// LastDay returns the last day to open a notification made available at
// madeAvailable, as midnight at the start of that day in Madrid.
func LastDay(madeAvailable time.Time) time.Time {
	y, m, d := madeAvailable.In(soap.Madrid).Date()
	return time.Date(y, m, d+PeriodDays, 0, 0, 0, 0, soap.Madrid)
}

// DaysLeft returns the calendar days from today, in Madrid, to lastDay: 0
// on the last day, negative after it.
func DaysLeft(lastDay, now time.Time) int {
	return civilDays(lastDay.In(soap.Madrid)) - civilDays(now.In(soap.Madrid))
}

// civilDays numbers the calendar date of t, so that a difference counts
// days without regard to summer time.
func civilDays(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}
