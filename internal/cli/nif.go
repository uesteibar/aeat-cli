package cli

import (
	"strings"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/style"
)

const usageNIFCheck = "aeat nif check NIF NAME"

// nifCheck asks the AEAT whether a NIF and a name go together. The name
// may come as one argument or as several words.
func (r *runner) nifCheck(args []string) outcome {
	if len(args) < 2 {
		return r.missingArg(usageNIFCheck)
	}
	var res proto.NIFCheckResult
	args = []string{args[0], strings.Join(args[1:], " ")}
	resp, perr := r.call(proto.VerbNIFCheck, proto.NIFCheckArgs{NIF: args[0], Name: args[1]}, &res)
	if perr != nil {
		return r.failed(perr, resp, "")
	}
	return outcome{result: res, text: r.nifText(forScreen(res)), warnings: resp.Warnings}
}

// nifText is a result, not an error: a NIF and a name apart get ✗ and no
// hint.
func (r *runner) nifText(res proto.NIFCheckResult) string {
	t := r.t
	about := r.out.Dim(" · " + res.NIF)
	var lines []string
	note := t.NIFApproximate
	switch res.Result {
	case proto.NIFIdentified:
		lines = append(lines, r.out.OK(r.out.Bold(t.NIFIdentified)+about))
	case proto.NIFSimilar:
		lines = append(lines, r.out.Warn(r.out.Bold(t.NIFSimilar)+about))
	case proto.NIFNotIdentified:
		lines = append(lines, r.out.Fail(r.out.Bold(t.NIFNotIdentified)+about))
		note = t.NIFApart
	default:
		lines = append(lines, r.out.Bold(res.Result)+about)
	}
	if res.CensusName != "" {
		for _, l := range r.out.KV([]style.Row{{Label: t.LabelCensusName, Value: res.CensusName}}) {
			lines = append(lines, resultIndent+l)
		}
	}
	lines = append(lines, resultIndent+r.out.Dim(note))
	return strings.Join(lines, "\n") + "\n"
}
