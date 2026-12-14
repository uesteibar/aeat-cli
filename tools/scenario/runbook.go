package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/uesteibar/aeat-cli/internal/config"
	"github.com/uesteibar/aeat-cli/internal/devinstance"
	"github.com/uesteibar/aeat-cli/internal/fakeaeat"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// The batch of the AEAT for the pre-production session, as
// the fake holds it: 10 notifications and 10 communications for the holder,
// made available on 2026-12-11. The session runs three days later.
const (
	runbookPerType  = 10
	runbookFirstN   = 101 // the notifications are 0000000000101 to 0000000000110
	runbookFirstC   = 201 // the communications are 0000000000201 to 0000000000210
	runbookLastDay  = "2026-12-21"
	runbookDaysLeft = 7
)

var (
	runbookMade = time.Date(2026, 12, 11, 9, 0, 0, 0, soap.Madrid)
	runbookNow  = time.Date(2026, 12, 14, 10, 0, 0, 0, soap.Madrid)
)

func runbookID(n int) string { return fmt.Sprintf("%013d", n) }

// runbookBatch is the default scenario of the fake with the batch as its
// only items.
func runbookBatch() *fakeaeat.Scenario {
	sc := fakeaeat.Default()
	sc.Now = runbookNow
	sc.Items = nil
	holder := sc.Census[0].NIF
	for i := range runbookPerType {
		made := runbookMade.Add(time.Duration(i) * time.Minute)
		sc.Items = append(sc.Items,
			fakeaeat.Item{ID: runbookID(runbookFirstN + i), Type: string(soap.TipoNotificacion), NIF: holder,
				Subject: fmt.Sprintf("Notificacion de prueba %d", i+1), MadeAvailable: made, State: fakeaeat.StatePending},
			fakeaeat.Item{ID: runbookID(runbookFirstC + i), Type: string(soap.TipoComunicacion), NIF: holder,
				Subject: fmt.Sprintf("Comunicacion de prueba %d", i+1), MadeAvailable: made, State: fakeaeat.StatePending})
	}
	return sc
}

func scenarioPreprodRunbook(s *sc) {
	in := s.up(devinstance.Settings{Comparecer: config.ComparecerOn}, "")
	s.control(in, "POST", "/scenario", runbookBatch())
	if err := devinstance.SetNow(s.ctx, in.Manifest, runbookNow); err != nil {
		s.fatal("move the clock: %v", err)
	}
	s.note("the fake holds the batch: %d notifications and %d communications made available on %s; now is %s; broker restarted, PID %d",
		runbookPerType, runbookPerType, runbookMade.Format(time.DateOnly), runbookNow.Format(time.RFC3339), in.Broker.PID)
	notification, other := runbookID(runbookFirstN), runbookID(runbookFirstN+1)
	communication := runbookID(runbookFirstC)

	s.note("step 1: aeat status")
	res := s.aeat(in.local, "status", "--json")
	s.ok(res)
	var st proto.StatusResult
	if s.decode(res, &st) {
		s.check(st.Comparecer == config.ComparecerOn, "comparecer on")
	}
	s.ok(s.aeat(in.local, "status"))
	s.check(count(s.calls(in, 0), soap.ServiceAcceso) == 0, "no Acceso")

	s.note("step 2: aeat notifications list --json")
	res = s.aeat(in.local, "notifications", "list", "--json")
	s.ok(res)
	var lr proto.ListResult
	if s.decode(res, &lr) {
		kinds, pending, deadlines := map[string]int{}, 0, 0
		for _, it := range lr.Items {
			kinds[it.Type]++
			if it.State == proto.StatePending {
				pending++
			}
			if it.Deadline != nil && it.Deadline.LastDay == runbookLastDay && it.Deadline.DaysLeft == runbookDaysLeft {
				deadlines++
			}
		}
		s.check(len(lr.Items) == 2*runbookPerType, "%d items", len(lr.Items))
		s.check(kinds[proto.KindNotification] == runbookPerType && kinds[proto.KindCommunication] == runbookPerType,
			"%d notifications, %d communications", kinds[proto.KindNotification], kinds[proto.KindCommunication])
		s.check(pending == 2*runbookPerType, "all %d pending", pending)
		s.check(deadlines == runbookPerType, "%d notifications with last day %s, %d days left", deadlines, runbookLastDay, runbookDaysLeft)
	}
	s.check(count(s.calls(in, 1), soap.ServiceAcceso) == 0, "only Consulta: a list opens nothing")

	s.note("step 3: aeat notifications show %s", notification)
	res = s.aeat(in.local, "notifications", "show", notification, "--json")
	s.ok(res)
	var it proto.Item
	if s.decode(res, &it) {
		s.check(it.State == proto.StatePending && it.Deadline != nil && it.Deadline.LastDay == runbookLastDay,
			"pending, last day %s", runbookLastDay)
	}
	s.ok(s.aeat(in.local, "notifications", "show", notification))
	s.check(count(s.calls(in, 1), soap.ServiceAcceso) == 0, "no Acceso: show opens nothing")

	s.note("step 4: aeat notifications download %s (a communication)", communication)
	out := s.outDir("communication")
	s.ok(s.aeat(in.local, "notifications", "download", communication, "--out", out))
	s.wantFiles(out, communication+".pdf", communication+".json")
	s.wantPDF(filepath.Join(out, communication+".pdf"))
	calls := s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1 && accessed(calls, communication), "one Acceso, for %s", communication)

	s.note("step 5: aeat notifications download %s (a pending notification)", other)
	out = s.outDir("pending")
	e := s.refused(s.aeat(in.local, "notifications", "download", other, "--out", out, "--json"), proto.CodeNotOpened)
	s.check(e.ID == other && e.Comparecer == config.ComparecerOn, "error.id %s, error.comparecer on", other)
	s.refused(s.aeat(in.local, "notifications", "download", other, "--out", out), proto.CodeNotOpened)
	s.wantNoFiles(out)
	s.check(count(s.calls(in, 1), soap.ServiceAcceso) == 0, "no Acceso: the broker refuses before the AEAT, so its 04 is not seen")

	s.note("step 6: aeat notifications comparecer %s", notification)
	opened := s.outDir("comparecer")
	res = s.aeat(in.local, "notifications", "comparecer", notification, "--out", opened, "--json")
	s.ok(res)
	var dr documentResult
	if s.decode(res, &dr) {
		s.check(dr.Item.State == proto.StateAccessed && dr.Item.Deadline == nil, "accessed now, no deadline")
		s.check(dr.Files.Certificate != "", "files.certificate is set")
	}
	s.wantFiles(opened, notification+".pdf", notification+".json", notification+"-certificate.pdf")
	s.wantPDF(filepath.Join(opened, notification+".pdf"))
	s.wantPDF(filepath.Join(opened, notification+"-certificate.pdf"))
	calls = s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1 && accessed(calls, notification), "one Acceso, for %s", notification)

	s.note("step 7: aeat notifications comparecer %s again", notification)
	again := s.outDir("again")
	e = s.refused(s.aeat(in.local, "notifications", "comparecer", notification, "--out", again, "--json"), proto.CodeAlreadyOpened)
	s.check(e.ID == notification && e.AEATCode == "", "error.id %s, no error.aeat_code", notification)
	s.wantNoFiles(again)
	s.check(count(s.calls(in, 1), soap.ServiceAcceso) == 0, "no Acceso: the list already says it is opened")

	s.note("step 8: aeat notifications download %s (the opened one)", notification)
	out = s.outDir("opened")
	s.ok(s.aeat(in.local, "notifications", "download", notification, "--out", out))
	s.wantFiles(out, notification+".pdf", notification+".json")
	s.wantPDF(filepath.Join(out, notification+".pdf"))
	calls = s.calls(in, 1)
	s.check(count(calls, soap.ServiceAcceso) == 1 && accessed(calls, notification), "one Acceso, for %s", notification)

	s.note("step 9: aeat notifications check")
	r := s.checkRun(in, proto.ExitNew)
	s.check(r.Pending == 2*runbookPerType-2 && len(r.Items) == r.Pending,
		"%d pending, %d reported: all but the opened notification and the downloaded communication", r.Pending, len(r.Items))
	s.aeat(in.local, "notifications", "check")
	s.check(count(s.calls(in, 1), soap.ServiceAcceso) == 0, "no Acceso: check never downloads or opens")
}
