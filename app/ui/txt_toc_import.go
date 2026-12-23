package ui

import (
	"fmt"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func (a *App) txtTocImportState() *ruleImportState[model.TxtTocRule] {
	if a.txtTocRules == nil {
		return nil
	}
	return &a.txtTocRules.ruleImportState
}

func (a *App) txtTocImportSpec() ruleImportSpec[model.TxtTocRule] {
	return ruleImportSpec[model.TxtTocRule]{
		importKind: importKindTextTocRule,
		parse:      func(text string) ([]*model.TxtTocRule, int, error) { return model.ParseTxtTocRules([]byte(text)) },
		load:       (*store.Store).TxtTocRules,
		save:       (*store.Store).SaveTxtTocRules,
		mutate:     a.mutateTxtTocRules,
		key:        func(r *model.TxtTocRule) any { return r.ID },
		same:       txtTocRuleSame,
		name:       func(r *model.TxtTocRule) string { return r.Name },
		rowKey:     func(r *model.TxtTocRule, state string) string { return fmt.Sprintf("%d:%s:%s", r.ID, r.Name, state) },
		meta: func(r *model.TxtTocRule) string {
			if r.Rule == "" {
				return locales.TxtTocEmptyRuleText()
			}
			return r.Rule
		},
		msg: ruleImportMessages{
			title:         locales.TxtTocImportTitle,
			placeholder:   locales.TxtTocImportPlaceholder,
			inputLabel:    locales.TxtTocImportInputLabel,
			preview:       locales.TxtTocImportPreview,
			fromFile:      locales.TxtTocImportFromFile,
			fromFileA11y:  locales.TxtTocImportFromFileLabel,
			confirm:       locales.TxtTocConfirmImport,
			confirmA11y:   locales.TxtTocConfirmImportLabel,
			busy:          locales.TxtTocImportBusy,
			pickTitle:     locales.TxtTocPickFileTitle,
			pickError:     locales.TxtTocPickFileError,
			readError:     locales.TxtTocReadFileError,
			emptyInput:    locales.TxtTocImportEmptyInput,
			parseError:    locales.TxtTocParseError,
			stateNew:      locales.TxtTocStateNew,
			stateExisting: locales.TxtTocStateExisting,
			stateUpdated:  locales.TxtTocStateUpdated,
			summary:       locales.TxtTocImportSummary,
			noValid:       locales.TxtTocImportNoValid,
			skipped:       locales.TxtTocImportSkipped,
			importError:   locales.TxtTocImportError,
			imported:      locales.TxtTocImported,
			skippedInline: locales.TxtTocImportSkippedInline,
			selectFirst:   locales.TxtTocImportSelectFirst,
			selectedCount: locales.TxtTocSelectedCount,
			itemA11y:      locales.TxtTocImportItemA11y,
		},
	}
}

func (a *App) openTxtTocImport(text string) {
	openRuleImport(a, a.txtTocImportState(), a.txtTocImportSpec(), text)
}

func (a *App) closeTxtTocImport() {
	closeRuleImport(a.txtTocImportState())
}

func (a *App) pickTxtTocImportFile() {
	pickRuleImportFile(a, a.txtTocImportState(), a.txtTocImportSpec())
}

func (a *App) txtTocImportDialog() {
	ruleImportDialog(a, a.txtTocImportState(), a.txtTocImportSpec())
}

func txtTocRuleSame(a, b *model.TxtTocRule) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.ID != b.ID || a.Name != b.Name || a.Rule != b.Rule || a.Example != b.Example ||
		a.SerialNumber != b.SerialNumber || a.Enable != b.Enable {
		return false
	}
	return extraJSONSame(a.Extra, b.Extra)
}
