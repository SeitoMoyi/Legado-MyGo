package ui

import (
	"legado-mygo/core/local"
	"legado-mygo/core/model"
	"legado-mygo/locales"
)

// Built-in names are stored in Chinese, in the database and in backups shared
// with Android. The helpers here translate them for showing only.

var builtinGroupLabels = map[int64]func() string{
	model.BookGroupAll:       locales.GroupAllFallback,
	model.BookGroupLocal:     locales.ShelfLocal,
	model.BookGroupAudio:     locales.GroupAudio,
	model.BookGroupNetNone:   locales.GroupNetNone,
	model.BookGroupLocalNone: locales.GroupLocalNone,
	model.BookGroupError:     locales.ShelfUpdateFailed,
}

// bookGroupLabel is the name to show for g. A built-in group is translated
// until the user renames it.
func bookGroupLabel(g *model.BookGroup) string {
	label := builtinGroupLabels[g.GroupID]
	if def := findBookGroup(model.DefaultBookGroups(), g.GroupID); label != nil && def != nil && g.GroupName == def.GroupName {
		return label()
	}
	return g.GroupName
}

// bookAuthorLabel is the author to show for b, "" when it has none.
func bookAuthorLabel(b *model.Book) string {
	if local.IsLocal(b) {
		return localAuthorLabel(b.Author)
	}
	return b.Author
}

// localAuthorLabel is the author to show for a local book by author.
func localAuthorLabel(author string) string {
	switch author {
	case local.DefaultTXTAuthor:
		return locales.LocalBookAuthor()
	case local.DefaultEPUBAuthor:
		return locales.ShelfUnknownAuthor()
	}
	return author
}
