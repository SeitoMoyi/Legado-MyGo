package backup

import (
	"fmt"
	"net/url"
	"strings"
)

// BookProgress matches Android Legado's BookProgress.kt JSON schema.
type BookProgress struct {
	Name            string `json:"name"`
	Author          string `json:"author"`
	DurChapterIndex int    `json:"durChapterIndex"`
	DurChapterPos   int    `json:"durChapterPos"`
	DurChapterTime  int64  `json:"durChapterTime"`
	DurChapterTitle string `json:"durChapterTitle"`
}

// SyncAction tells the caller what to do after comparing local and remote progress.
type SyncAction int

const (
	SyncNone SyncAction = iota
	SyncJump
	SyncConfirmJump
	SyncUpload
	SyncConfirmRollback
	SyncOutOfBounds
)

func (a SyncAction) String() string {
	switch a {
	case SyncNone:
		return "none"
	case SyncJump:
		return "jump"
	case SyncConfirmJump:
		return "confirm_jump"
	case SyncUpload:
		return "upload"
	case SyncConfirmRollback:
		return "confirm_rollback"
	case SyncOutOfBounds:
		return "out_of_bounds"
	default:
		return fmt.Sprintf("SyncAction(%d)", int(a))
	}
}

// normalizeFileName matches Android's StringExtensions.normalizeFileName.
func normalizeFileName(name string) string {
	replacer := strings.NewReplacer(
		`\`, "_", "/", "_", ":", "_", "*", "_", "?", "_",
		`"`, "_", "<", "_", ">", "_", "|", "_",
	)
	return replacer.Replace(name)
}

// replaceReservedChar matches Android's UrlUtil.replaceReservedChar exactly.
func replaceReservedChar(text string) string {
	replacer := strings.NewReplacer(
		"%", "%25",
		" ", "%20",
		`"`, "%22",
		"#", "%23",
		"&", "%26",
		"(", "%28",
		")", "%29",
		"+", "%2B",
		",", "%2C",
		"/", "%2F",
		":", "%3A",
		";", "%3B",
		"<", "%3C",
		"=", "%3D",
		">", "%3E",
		"?", "%3F",
		"@", "%40",
		`\`, "%5C",
		"|", "%7C",
	)
	return replacer.Replace(text)
}

// ProgressFileName matches Android's AppWebDav.getProgressFileName.
func ProgressFileName(name, author string) string {
	base := normalizeFileName(name + "_" + author)
	return replaceReservedChar(base) + ".json"
}

// progressURLSegment encodes a progress file name for HTTP request paths
// without double-encoding percent escapes already produced by ProgressFileName.
func progressURLSegment(fileName string) string {
	// Split on %XX sequences and escape only non-ASCII/unreserved chars in between.
	var sb strings.Builder
	for i := 0; i < len(fileName); {
		if fileName[i] == '%' && i+2 < len(fileName) && isHex(fileName[i+1]) && isHex(fileName[i+2]) {
			sb.WriteString(fileName[i : i+3])
			i += 3
			continue
		}
		j := i
		for j < len(fileName) && !(fileName[j] == '%' && j+2 < len(fileName) && isHex(fileName[j+1]) && isHex(fileName[j+2])) {
			j++
		}
		sb.WriteString(url.PathEscape(fileName[i:j]))
		i = j
	}
	return sb.String()
}

func isHex(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// CompareProgress compares two reading positions lexicographically by
// (durChapterIndex, durChapterPos), ignoring device clocks.
// Returns >0 if a is ahead of b, <0 if behind, 0 if equal.
func CompareProgress(a, b BookProgress) int {
	if a.DurChapterIndex != b.DurChapterIndex {
		if a.DurChapterIndex > b.DurChapterIndex {
			return 1
		}
		return -1
	}
	if a.DurChapterPos != b.DurChapterPos {
		if a.DurChapterPos > b.DurChapterPos {
			return 1
		}
		return -1
	}
	return 0
}

// DecideProgressSync chooses the sync action according to the spec's conflict matrix.
func DecideProgressSync(local BookProgress, remote *BookProgress, totalChapters int, plus bool, manual bool) SyncAction {
	if remote == nil {
		if !manual && plus {
			return SyncUpload
		}
		return SyncNone
	}
	cmp := CompareProgress(*remote, local)
	if cmp == 0 {
		return SyncNone
	}
	if cmp > 0 {
		// Remote is ahead of local.
		if totalChapters > 0 && remote.DurChapterIndex >= totalChapters {
			return SyncOutOfBounds
		}
		if manual {
			return SyncJump
		}
		if plus {
			return SyncConfirmJump
		}
		return SyncJump
	}
	// Local is ahead of remote (cmp < 0).
	if manual {
		return SyncConfirmRollback
	}
	if plus {
		return SyncUpload
	}
	return SyncNone
}
