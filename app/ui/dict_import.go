package ui

import (
	"fmt"

	"legado-mygo/core/model"
	"legado-mygo/core/store"
	"legado-mygo/locales"
)

func (a *App) dictImportState() *ruleImportState[model.DictRule] {
	if a.dictRules == nil {
		return nil
	}
	return &a.dictRules.ruleImportState
}

func (a *App) dictImportSpec() ruleImportSpec[model.DictRule] {
	return ruleImportSpec[model.DictRule]{
		importKind: importKindDictRule,
		parse:      model.ParseDictRules,
		load:       (*store.Store).DictRules,
		save:       (*store.Store).SaveDictRules,
		mutate:     a.mutateDictRules,
		key:        func(r *model.DictRule) any { return r.Name },
		same:       dictRuleSame,
		name:       func(r *model.DictRule) string { return r.Name },
		rowKey:     func(r *model.DictRule, state string) string { return fmt.Sprintf("%s:%s", r.Name, state) },
		meta:       func(r *model.DictRule) string { return r.URLRule },
		msg: ruleImportMessages{
			title:         locales.DictImportTitle,
			placeholder:   locales.DictImportPlaceholder,
			inputLabel:    locales.DictImportInputLabel,
			preview:       locales.DictImportPreview,
			fromFile:      locales.DictImportFromFile,
			fromFileA11y:  locales.DictImportFromFile,
			confirm:       locales.DictConfirmImport,
			confirmA11y:   locales.DictConfirmImportLabel,
			busy:          locales.DictImportBusy,
			pickTitle:     locales.DictPickFileTitle,
			pickError:     locales.DictPickFileError,
			readError:     locales.DictReadFileError,
			emptyInput:    locales.DictImportEmptyInput,
			parseError:    locales.DictParseError,
			stateNew:      locales.DictStateNew,
			stateExisting: locales.DictStateExisting,
			stateUpdated:  locales.DictStateUpdated,
			summary:       locales.DictImportSummary,
			noValid:       locales.DictImportNoValid,
			skipped:       locales.DictImportSkipped,
			importError:   locales.DictImportError,
			imported:      locales.DictImported,
			skippedInline: locales.DictImportSkippedInline,
			selectFirst:   locales.DictImportSelectFirst,
			selectedCount: locales.DictSelectedCount,
			itemA11y:      locales.DictImportItemA11y,
		},
	}
}

func (a *App) openDictImport(text string) {
	openRuleImport(a, a.dictImportState(), a.dictImportSpec(), text)
}

func (a *App) closeDictImport() {
	closeRuleImport(a.dictImportState())
}

func (a *App) pickDictImportFile() {
	pickRuleImportFile(a, a.dictImportState(), a.dictImportSpec())
}

func (a *App) dictImportDialog() {
	ruleImportDialog(a, a.dictImportState(), a.dictImportSpec())
}

func dictRuleSame(a, b *model.DictRule) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Name != b.Name || a.URLRule != b.URLRule || a.ShowRule != b.ShowRule || a.Enabled != b.Enabled || a.SortNumber != b.SortNumber {
		return false
	}
	return extraJSONSame(a.Extra, b.Extra)
}
