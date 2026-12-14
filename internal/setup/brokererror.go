package setup

import (
	"strings"

	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// catalogMark heads the lines of failure of the text of the CLI.
const catalogMark = "✗ "

// KeyText is what a person reads about an error of the key of the broker,
// which is in a TPM or in a keychain. It reports false for any other error.
func KeyText(t *i18n.Text, e *proto.Error) (string, bool) {
	switch {
	case e.Code == proto.CodeApprovalWrong && e.Detail == proto.DetailKeychain:
		return t.ApprovalWrongKeychain, true
	case e.Code == proto.CodeInternal && e.Detail == proto.DetailKeychain:
		return t.KeychainNotSigned, true
	case e.Code == proto.CodeInternal && e.Detail == proto.DetailTPM:
		return t.TPMNotSigned, true
	}
	return "", false
}

// BrokerLine is the line, without its mark, for an error of the broker that
// the catalog can say whole: one of its key, or a broker that is not there.
// Its own message is in English.
func BrokerLine(lang i18n.Lang, e *proto.Error) (string, bool) {
	t := lang.T()
	text, ok := KeyText(t, e)
	if !ok && (e.Code == proto.CodeBrokerDown || e.Detail == proto.DetailNoBroker) {
		text, ok = t.BrokerNoAnswer, true
	}
	return strings.TrimPrefix(text, catalogMark), ok
}
