package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/soap"
	"github.com/uesteibar/aeat-cli/internal/style"
)

// Usage lines for a missing argument. Commands are the same in both
// languages.
const (
	usageShow       = "aeat notifications show ID"
	usageDownload   = "aeat notifications download ID [--out DIR]"
	usageComparecer = "aeat notifications comparecer ID [--out DIR]"
)

// idDigits is the length of the identifier of an item.
const idDigits = 13

// call finds the broker and sends one request. When the broker asks for
// the password of the certificate, the person types it on the terminal,
// once a run, and the request goes again with it. The broker asks before
// it calls the AEAT, so the first request did nothing.
func (r *runner) call(verb string, args, result any) (proto.Response, *proto.Error) {
	target, perr := client.Locator{Getenv: r.env.Getenv, SystemSocket: r.env.SystemSocket, Session: r.env.Session}.Locate()
	r.target = target
	if perr != nil {
		return proto.Response{}, perr
	}
	resp, perr := target.DoApproved(r.ctx, verb, args, r.approval, result)
	if perr == nil || perr.Code != proto.CodeApprovalRequired || r.approval != nil {
		return resp, perr
	}
	password, err := r.readPassword(approvalAction(verb, args))
	if err != nil {
		return resp, perr
	}
	r.approval = &proto.Approval{Password: password, RememberSeconds: r.remember}
	return target.DoApproved(r.ctx, verb, args, r.approval, result)
}

const maxPromptTarget = 64

// approvalAction describes the CLI command and sanitized target shown in the
// password prompt.
func approvalAction(verb string, args any) string {
	cmd := strings.ReplaceAll(verb, ".", " ")
	var target string
	switch a := args.(type) {
	case proto.ItemArgs:
		target = a.ID
	case proto.ReceiptArgs:
		target = a.Receipt
	case proto.NIFCheckArgs:
		target = a.NIF
	case proto.CertificateRequestArgs:
		target = a.Type
	case proto.CertificateDownloadArgs:
		target = a.Reference
	case proto.DeclarationsArgs:
		var parts []string
		if a.Year != "" {
			parts = append(parts, a.Year)
		}
		if a.Model != "" {
			parts = append(parts, a.Model)
		}
		target = strings.Join(parts, " ")
	}
	target = sanitizePromptTarget(target)
	if target == "" {
		return cmd
	}
	return cmd + " " + target
}

// sanitizePromptTarget replaces every byte outside printable ASCII (0x20..0x7e)
// with '?' and caps the result to maxPromptTarget bytes so caller arguments
// cannot inject control sequences or rewrite the terminal prompt.
func sanitizePromptTarget(s string) string {
	if s == "" {
		return ""
	}
	truncated := len(s) > maxPromptTarget
	if truncated {
		s = s[:maxPromptTarget-3]
	}
	out := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			out[i] = '?'
		} else {
			out[i] = s[i]
		}
	}
	if truncated {
		return string(out) + "..."
	}
	return string(out)
}

func (r *runner) list(args []string) outcome {
	if len(args) > 0 {
		return r.extraArg(args[0])
	}
	a := proto.ListArgs{Pending: r.line.has(flagPending), Type: r.flag(flagType), From: r.flag(flagFrom), To: r.flag(flagTo)}
	if r.line.has(flagType) && a.Type != proto.TypeNotifications && a.Type != proto.TypeCommunications && a.Type != proto.TypeAll {
		return r.usage(r.t.BadType, a.Type)
	}
	var from, to time.Time
	for _, d := range []struct {
		flag string
		day  *time.Time
	}{{flagFrom, &from}, {flagTo, &to}} {
		if !r.line.has(d.flag) {
			continue
		}
		day, err := time.Parse(time.DateOnly, r.flag(d.flag))
		if err != nil {
			return r.usage(r.t.BadDate, d.flag, r.flag(d.flag))
		}
		*d.day = day
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		return r.usageLine(r.t.BadRange)
	}
	var res proto.ListResult
	resp, perr := r.call(proto.VerbList, a, &res)
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	return outcome{result: res, text: r.listText(forScreen(res), a), warnings: resp.Warnings}
}

// Columns of the list table, and the width of the subject worth more
// than the columns that go first.
const (
	listColType = 1 + iota
	_
	listColAvailable
	_
	listColSubject
	subjectWant = 24
)

// lookFurther is the hint of an empty default window: one more window of
// the longest range the AEAT accepts.
const lookFurther = "aeat notifications list --from %s"

func (r *runner) listText(res proto.ListResult, a proto.ListArgs) string {
	t := r.t
	span := r.out.Dim(" · " + r.span(res.From, res.To))
	if len(res.Items) == 0 {
		head := t.Empty
		if a.Pending {
			head = t.NothingPending
		}
		text := r.out.Bold(head) + span + "\n"
		if from, err := time.Parse(time.DateOnly, res.From); err == nil && !a.Pending && a.From == "" && a.To == "" {
			text += r.out.Hint(sprintf(lookFurther, from.AddDate(0, 0, -soap.MaxRangeDays).Format(time.DateOnly))) + "\n"
		}
		return text
	}
	rows := make([][]string, len(res.Items))
	for i, it := range res.Items {
		rows[i] = []string{
			it.ID, r.kind(it.Type), r.state(it.State), r.day(it.MadeAvailable), r.lastDay(it), it.Subject,
		}
	}
	table := r.out.Table(style.Table{
		Header: []string{t.ColID, t.ColType, t.ColState, t.ColAvailable, t.ColLastDay, t.ColSubject},
		Rows:   rows,
		Width:  r.width,
		Fit:    listColSubject,
		Drop:   []int{listColAvailable, listColType},
		Want:   subjectWant,
	})
	return r.out.Bold(r.lang.Items(len(res.Items))) + span + "\n\n" + strings.Join(table, "\n") + "\n"
}

// span writes two YYYY-MM-DD dates as "2 sep – 1 dic 2026".
func (r *runner) span(from, to string) string {
	f, ferr := time.Parse(time.DateOnly, from)
	t, terr := time.Parse(time.DateOnly, to)
	if ferr != nil || terr != nil {
		return from + " – " + to
	}
	return style.Span(r.lang, f, t)
}

func (r *runner) kind(k string) string {
	switch k {
	case proto.KindNotification:
		return r.t.Notification
	case proto.KindCommunication:
		return r.t.Communication
	}
	return k
}

func (r *runner) state(s string) string {
	switch s {
	case proto.StatePending:
		return r.t.StatePending
	case proto.StateRejected:
		return r.t.StateRejected
	case proto.StateAccessed:
		return r.t.StateAccessed
	}
	return s
}

// isoDate writes a YYYY-MM-DD date for people.
func (r *runner) isoDate(s string) string {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return s
	}
	return r.lang.Date(d)
}

// madrid reads an RFC 3339 time in the time of Madrid.
func madrid(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.In(soap.Madrid), true
}

// day writes the date of an RFC 3339 time, in Madrid, without the year of
// today.
func (r *runner) day(s string) string {
	t, ok := madrid(s)
	if !ok {
		return s
	}
	return style.Day(r.lang, t, r.env.Now())
}

// closeDays is how near a deadline of a pending item is bold: every real
// notification deadline is 10 days, so a pending one is always bold.
const closeDays = 10

// lastDay writes the deadline of an item for a table: "9 dic · 8 días",
// "hoy" on the day, "vencido" in red after it, or "-" without one.
func (r *runner) lastDay(it proto.Item) string {
	return r.deadline(it, func(d time.Time) string { return style.Day(r.lang, d, r.env.Now()) })
}

// deadline writes the deadline of an item with the date as date writes
// it; bold when the item is pending and the deadline is close.
func (r *runner) deadline(it proto.Item, date func(time.Time) string) string {
	d := it.Deadline
	if d == nil {
		return "-"
	}
	day := d.LastDay
	if t, err := time.Parse(time.DateOnly, d.LastDay); err == nil {
		day = date(t)
	}
	switch {
	case d.DaysLeft < 0:
		return r.out.Red(day + " · " + r.t.Passed)
	case d.DaysLeft == 0:
		day += " · " + r.t.Today
	default:
		day += " · " + r.lang.Days(d.DaysLeft)
	}
	if it.State == proto.StatePending && d.DaysLeft <= closeDays {
		return r.out.Bold(day)
	}
	return day
}

// itemID checks the one argument of show, download and comparecer.
func (r *runner) itemID(args []string, usage string) (string, *outcome) {
	if o := r.exactArgs(args, 1, usage); o != nil {
		return "", o
	}
	id := args[0]
	if len(id) != idDigits || strings.Trim(id, "0123456789") != "" {
		o := r.usage(r.t.BadID, id)
		return "", &o
	}
	return id, nil
}

func (r *runner) show(args []string) outcome {
	id, bad := r.itemID(args, usageShow)
	if bad != nil {
		return *bad
	}
	var it proto.Item
	resp, perr := r.call(proto.VerbShow, proto.ItemArgs{ID: id}, &it)
	if perr != nil {
		return r.failed(perr, resp, id)
	}
	return outcome{result: it, text: r.showText(forScreen(it)), warnings: resp.Warnings}
}

// showText heads with the subject, then a KV block, the legal rule dim,
// and download as the next command for an opened one or a communication.
func (r *runner) showText(it proto.Item) string {
	t := r.t
	lines := []string{
		r.out.Bold(it.Subject),
		r.out.Dim(strings.Join([]string{r.kind(it.Type), r.state(it.State), it.ID}, " · ")),
		"",
	}
	var rows []style.Row
	row := func(label, value string) {
		if value != "" {
			rows = append(rows, style.Row{Label: label, Value: value})
		}
	}
	available := it.MadeAvailable
	if at, ok := madrid(it.MadeAvailable); ok {
		available = r.lang.Date(at) + " " + at.Format(clockFormat)
	}
	row(t.LabelAvailable, available)
	if it.Deadline != nil {
		row(t.LabelLastDay, r.deadline(it, r.lang.Date))
	}
	row(t.LabelHolder, it.Holder)
	if it.Recipient != it.Holder {
		row(t.LabelRecipient, it.Recipient)
	}
	role := map[string]string{string(soap.RolTitular): t.RoleHolder, string(soap.RolAutorizado): t.RoleAuthorized}[it.Role]
	if role == "" {
		role = it.Role
	}
	row(t.LabelRole, role)
	lines = append(lines, r.out.KV(rows)...)
	var tail []string
	switch {
	case it.State == proto.StatePending && it.Deadline != nil:
		tail = append(tail, r.out.Dim(t.ShowPendingRule))
	case it.State == proto.StateRejected:
		tail = append(tail, r.out.Dim(t.ShowRejectedRule))
	}
	// No comparecer hint: the switch is not in the item, and asking the
	// broker for it would spend a second request of the caller's limit.
	if it.Type == proto.KindCommunication || it.State == proto.StateAccessed {
		tail = append(tail, r.out.Hint(sprintf(fixDownload, it.ID)))
	}
	if len(tail) > 0 {
		lines = append(append(lines, ""), tail...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// savedFiles is the "files" field of the result of download and comparecer.
type savedFiles struct {
	Document    string `json:"document"`
	Metadata    string `json:"metadata"`
	Certificate string `json:"certificate,omitempty"`
}

// documentResult is the result of download and comparecer for --json: the
// item, its metadata, and where the files are. The PDFs go to files, not to
// standard output.
type documentResult struct {
	Item     proto.Item      `json:"item"`
	Metadata *proto.Metadata `json:"metadata,omitempty"`
	Files    savedFiles      `json:"files"`
}

// metadataFile is the content of ID.json.
type metadataFile struct {
	Item     proto.Item      `json:"item"`
	Metadata *proto.Metadata `json:"metadata,omitempty"`
}

func (r *runner) download(args []string) outcome {
	return r.document(args, proto.VerbDownload, usageDownload)
}

func (r *runner) comparecer(args []string) outcome {
	return r.document(args, proto.VerbComparecer, usageComparecer)
}

// document runs download or comparecer: it checks the folder and that no
// file would be overwritten before it calls the broker, then writes the
// files, readable by the user only. A comparecer that finds its files already
// there asks for the state first, so that an opened item answers
// already_opened, not "file exists". It does not ask otherwise: a broker with
// comparecer off must see no call to the AEAT.
func (r *runner) document(args []string, verb, usage string) outcome {
	id, bad := r.itemID(args, usage)
	if bad != nil {
		return *bad
	}
	dir, bad := r.outDir()
	if bad != nil {
		return *bad
	}
	files := savedFiles{
		Document:    filepath.Join(dir, id+".pdf"),
		Metadata:    filepath.Join(dir, id+".json"),
		Certificate: filepath.Join(dir, id+"-certificate.pdf"),
	}
	for _, p := range []string{files.Document, files.Metadata, files.Certificate} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			// A file in the way is most likely from the first comparecer:
			// say that the item is opened, which is the real answer.
			if o := r.openedAlready(verb, id); o != nil {
				return *o
			}
			return r.fileExists(p)
		}
	}
	var res proto.DocumentResult
	resp, perr := r.call(verb, proto.ItemArgs{ID: id}, &res)
	if perr != nil {
		return r.failed(perr, resp, id)
	}
	if len(res.Certificate) == 0 {
		files.Certificate = ""
	}
	if err := writeDocument(res, files); err != nil {
		o := r.failed(proto.Errorf(proto.CodeInternal, "write the files: %v", err), resp, id)
		if verb == proto.VerbComparecer {
			o.lines = append(o.lines, sprintf(r.t.DownloadHint, id))
		}
		return o
	}
	lines := []string{r.out.OK(r.out.Bold(r.t.Downloaded) + " " + id)}
	if verb == proto.VerbComparecer {
		lines = []string{
			r.out.OK(r.out.Bold(r.t.Opened) + " " + sprintf(r.t.OpenedItem, id)),
			resultIndent + r.t.OpenedLegal,
		}
	}
	for _, p := range []string{files.Document, files.Certificate, files.Metadata} {
		if p != "" {
			lines = append(lines, resultIndent+r.shownPath(p))
		}
	}
	return outcome{
		result:   documentResult{Item: res.Item, Metadata: res.Metadata, Files: files},
		text:     strings.Join(lines, "\n") + "\n",
		warnings: resp.Warnings,
	}
}

// resultIndent puts the lines under a result after its mark.
const resultIndent = "  "

// shownPath writes a file the CLI saved: relative to the current folder
// when it is inside it, the folder dim and the name normal.
func (r *runner) shownPath(path string) string {
	cwd, _ := os.Getwd()
	dir, name := splitPath(path, cwd)
	return r.out.Dim(dir) + name
}

// splitPath splits an absolute path into the folder, with its slash, and
// the name; the folder is ./… when it is inside cwd.
func splitPath(path, cwd string) (dir, name string) {
	dir, name = filepath.Split(path)
	if cwd == "" {
		return dir, name
	}
	rel, err := filepath.Rel(cwd, filepath.Dir(path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return dir, name
	}
	if rel == "." {
		return "./", name
	}
	return "./" + rel + string(filepath.Separator), name
}

// openedAlready asks the broker for the state of the item (show: no legal
// effect) when a comparecer finds a file in its way. It returns the
// already_opened answer when the notification is opened, and nil otherwise,
// also when the broker cannot say: the file error then stands.
func (r *runner) openedAlready(verb, id string) *outcome {
	if verb != proto.VerbComparecer {
		return nil
	}
	var it proto.Item
	if _, perr := r.call(proto.VerbShow, proto.ItemArgs{ID: id}, &it); perr != nil {
		return nil
	}
	if it.Type != proto.KindNotification || it.State != proto.StateAccessed {
		return nil
	}
	e := proto.Errorf(proto.CodeAlreadyOpened, "the notification %s is already opened: download it", id)
	e.ID = id
	o := r.failed(e, proto.Response{}, id)
	return &o
}

// writeDocument writes the files of an item, never over an existing file.
// On failure it removes the files it wrote.
func writeDocument(res proto.DocumentResult, files savedFiles) error {
	meta, err := json.MarshalIndent(metadataFile{Item: res.Item, Metadata: res.Metadata}, "", "  ")
	if err != nil {
		return err
	}
	type file struct {
		path string
		data []byte
	}
	todo := []file{{files.Document, res.Document}, {files.Metadata, append(meta, '\n')}}
	if files.Certificate != "" {
		todo = append(todo, file{files.Certificate, res.Certificate})
	}
	var written []string
	for _, f := range todo {
		err := writeNew(f.path, f.data)
		if err == nil {
			written = append(written, f.path)
			continue
		}
		for _, p := range written {
			os.Remove(p)
		}
		return err
	}
	return nil
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
