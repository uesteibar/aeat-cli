package cli

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/uesteibar/aeat-cli/internal/client"
	"github.com/uesteibar/aeat-cli/internal/i18n"
	"github.com/uesteibar/aeat-cli/internal/proto"
)

// langFile holds the language a user saved with aeat lang, in the
// configuration directory of the user.
const langFile = "cli.toml"

type savedLang struct {
	Lang string `toml:"lang"`
}

// langPath is the saved choice of the user, or "" without a configuration
// directory.
func (r *runner) langPath() string {
	dir := client.ConfigDir(r.env.Getenv)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, langFile)
}

// readSaved returns the saved language. A missing or broken file counts as
// no choice: the language must never stop a command.
func (r *runner) readSaved() string {
	path := r.langPath()
	if path == "" {
		return ""
	}
	var s savedLang
	if _, err := toml.DecodeFile(path, &s); err != nil {
		return ""
	}
	return s.Lang
}

// chooseLanguage sets the language: --lang, AEAT_LANG, the saved choice,
// Spanish. An unknown --lang or AEAT_LANG is a usage error, written in the
// language the next sources give.
func (r *runner) chooseLanguage() *outcome {
	flag, env, saved := r.flag(flagLang), r.env.Getenv(i18n.EnvLang), r.readSaved()
	lang, source, err := i18n.Resolve(flag, env, saved)
	if err == nil {
		r.setLang(lang, source)
		return nil
	}
	bad := flag
	if _, ok := i18n.Parse(flag); ok || flag == "" {
		bad = env
		env = ""
	}
	if lang, source, err = i18n.Resolve("", env, saved); err != nil {
		lang, source = i18n.Default, i18n.SourceDefault
	}
	r.setLang(lang, source)
	o := r.usage(r.t.UnknownLang, bad)
	return &o
}

func (r *runner) setLang(l i18n.Lang, s i18n.Source) {
	r.lang, r.source, r.t = l, s, l.T()
}

// langResult is the result of aeat lang --json.
type langResult struct {
	Lang   i18n.Lang   `json:"lang"`
	Source i18n.Source `json:"source"`
	File   string      `json:"file"`
}

// langCommand shows the language, or saves a choice.
func (r *runner) langCommand(args []string) outcome {
	if len(args) > 1 {
		return r.extraArg(args[1])
	}
	path := r.langPath()
	if len(args) == 0 {
		from := map[i18n.Source]string{
			i18n.SourceFlag: r.t.FromFlag, i18n.SourceEnv: r.t.FromEnv,
			i18n.SourceSaved: sprintf(r.t.FromSaved, path), i18n.SourceDefault: r.t.FromDefault,
		}[r.source]
		return outcome{
			result: langResult{r.lang, r.source, path},
			text:   sprintf(r.t.LangShow, r.langName(r.lang), from) + "\n",
		}
	}
	chosen, ok := i18n.Parse(args[0])
	if !ok {
		return r.usage(r.t.UnknownLang, args[0])
	}
	if path == "" {
		return r.failed(proto.Errorf(proto.CodeNotSetUp, "no configuration directory: set HOME or %s", client.EnvConfigDir), proto.Response{}, "")
	}
	if err := saveLang(path, chosen); err != nil {
		return r.failed(proto.Errorf(proto.CodeInternal, "save the language: %v", err), proto.Response{}, "")
	}
	overridden := r.source == i18n.SourceFlag || r.source == i18n.SourceEnv
	if !overridden {
		r.setLang(chosen, i18n.SourceSaved)
	}
	text := sprintf(r.t.LangSaved, r.langName(chosen), path) + "\n"
	if overridden {
		text += r.t.LangOverride + "\n"
	}
	return outcome{result: langResult{chosen, i18n.SourceSaved, path}, text: text}
}

func (r *runner) langName(l i18n.Lang) string {
	if l == i18n.EN {
		return r.t.LangEN
	}
	return r.t.LangES
}

// saveLang writes the choice, readable by the user only.
func saveLang(path string, l i18n.Lang) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = toml.NewEncoder(f).Encode(savedLang{Lang: string(l)})
	return errors.Join(err, f.Chmod(0o600), f.Close())
}
