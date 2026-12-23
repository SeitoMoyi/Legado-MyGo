package model

// Setting ranges shared by downloads, reader preferences and backups.
const (
	MinThreads        = 1
	MaxThreads        = 16
	MinPreDownloadNum = 0
	MaxPreDownloadNum = 20

	MinBookshelfLayout = BookshelfLayoutList
	MaxBookshelfLayout = BookshelfLayout6
	MinBookshelfSort   = BookshelfSortReadTime
	MaxBookshelfSort   = BookshelfSortAuthor
)

// Clamp limits v to [lo, hi].
func Clamp(v, lo, hi int) int { return min(max(v, lo), hi) }
