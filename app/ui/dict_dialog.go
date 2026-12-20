package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"legado-mygo/app/ui/kit"
	"legado-mygo/locales"
)

func (a *App) dictDialogView() {
	st := a.dictRules
	if st == nil {
		return
	}
	myui.Watch(st.dialogOpen.Get, func(open, was bool) {
		if was && !open {
			st.dialogRun++
			st.cancelDictSearch()
			st.dialogLoading.Set(false)
		}
	})
	keyboardDialog(st.dialogOpen, func(panel myui.Element) {
		panel.Label(locales.DictTitle()).Style(
			s.Width(640), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)), s.Gap(10),
		)
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			myui.Text(locales.DictTitle()).Style(s.FontSize(17), s.FontWeight(s.Bold), s.Grow(1))
			// It takes the focus on opening: the word field would bring up a
			// phone's keyboard over the results.
			kit.PlainButton(locales.DictClose()).OnClick(func() { a.closeDictDialog() }).AutoFocus(myui.FocusOptions{NoRing: true})
		})
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.TextInput(st.word).Placeholder(locales.DictWordPlaceholder()).Label(locales.DictWordLabel()).Style(s.Grow(1), s.MinWidth(0))
			kit.PlainPrimaryButton(locales.DictQuery()).Label(locales.DictQueryLabel()).OnClick(func() {
				a.loadDictTab(st.dialogTab.Peek())
			})
		})

		myui.Show(func() bool { return st.dialogBusy.Get() }, func() {
			myui.Text(locales.DictLoadingRules()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})

		myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
			myui.Dynamic(func() {
				rules := st.dialogRules.Get()
				for i, r := range rules {
					idx := i
					name := r.Name
					kit.PlainButton(name).Label(locales.DictTabA11y(name)).OnClick(func() {
						a.loadDictTab(idx)
					}).Style(s.Dynamic(func() s.Attr {
						if st.dialogTab.Get() == idx {
							return selectedButtonStyle()
						}
						return s.Of()
					}))
				}
			})
		})

		myui.Show(func() bool { return st.dialogErr.Get() != "" }, func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
				myui.Text(st.dialogErr).Style(s.FontSize(13), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0))
				kit.PlainButton(locales.DictRetry()).Label(locales.DictRetryLabel()).Disabled(st.dialogLoading).OnClick(func() {
					a.loadDictTab(st.dialogTab.Peek())
				})
			})
		})

		myui.Show(st.dialogLoading, func() {
			myui.Text(locales.DictSearching()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
		})

		myui.ScrollView().Style(
			s.Width(s.Fill), s.Grow(1), s.MinHeight(140), s.MaxHeight(460),
			s.Padding(4, 2),
		).Children(func() {
			blocks := myui.NewMemoFunc(func() []htmlBlock {
				return readableHTML(st.dialogResult.Get())
			}, nil)
			myui.Show(func() bool {
				return st.dialogResult.Get() != "" && !st.dialogLoading.Get()
			}, func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(4, 2)).Children(func() {
					myui.Dynamic(func() {
						for _, blk := range blocks.Get() {
							block := blk
							myui.RichText(func() {
								for _, run := range block.runs {
									r := run
									if r.url != "" && myui.SafeToOpen(r.url) {
										myui.Link(r.text, r.url)
									} else {
										myui.Text(r.text)
									}
								}
							}).Style(s.FontSize(14), s.LineHeight(1.5), s.Width(s.Fill))
						}
					})
				})
			}, func() {
				myui.Show(func() bool {
					return st.dialogResult.Get() == "" && st.dialogErr.Get() == "" &&
						!st.dialogLoading.Get() && !st.dialogBusy.Get() && len(st.dialogRules.Get()) > 0
				}, func() {
					myui.Text(locales.DictNoResult()).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
				})
			})
		})

		myui.Text(func() string {
			if tab := st.dialogTab.Get(); tab >= 0 && tab < len(st.dialogRules.Get()) {
				return locales.DictCurrent(st.dialogRules.Get()[tab].Name)
			}
			return ""
		}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
}
