package local

import "errors"

var (
	// ErrEmptyFile is returned when an imported local file has zero bytes.
	ErrEmptyFile = errors.New("文件内容为空")
	// ErrEmptyTXT is returned when a TXT file has no content to read.
	ErrEmptyTXT = errors.New("TXT 文件为空")
	// ErrImportDir is returned when a folder is picked for import.
	ErrImportDir = errors.New("不能导入目录，请选择 TXT 或 EPUB 文件")
	// ErrEPUBNoOPF means an EPUB archive has no package document.
	ErrEPUBNoOPF = errors.New("EPUB 缺少 package (.opf) 文件")
	// ErrEPUBNoChapters means an EPUB archive yielded no readable chapters.
	ErrEPUBNoChapters = errors.New("EPUB 中没有可阅读的章节")
)

// UnsupportedFormatError means a local file's format is not supported.
type UnsupportedFormatError struct{ Ext string }

func (e *UnsupportedFormatError) Error() string { return "暂不支持该本地格式：" + e.Ext }

// OpenFileError means a local book file could not be opened.
type OpenFileError struct {
	Err error
	TXT bool
}

func (e *OpenFileError) Error() string {
	if e.TXT {
		return "打开本地 TXT 失败：" + e.Err.Error()
	}
	return "打开本地文件失败：" + e.Err.Error()
}
func (e *OpenFileError) Unwrap() error { return e.Err }

// ReadFileError means a local TXT file could not be read.
type ReadFileError struct{ Err error }

func (e *ReadFileError) Error() string { return "读取 TXT 文件失败：" + e.Err.Error() }
func (e *ReadFileError) Unwrap() error { return e.Err }

// EPUBError wraps a failure at one stage of reading an EPUB archive.
type EPUBError struct {
	Op  string // "open", "read_opf" or "parse_opf"
	Err error
}

func (e *EPUBError) Error() string {
	switch e.Op {
	case "open":
		return "打开 EPUB 文件失败：" + e.Err.Error()
	case "read_opf":
		return "读取 EPUB 包描述失败：" + e.Err.Error()
	default:
		return "解析 EPUB OPF 失败：" + e.Err.Error()
	}
}
func (e *EPUBError) Unwrap() error { return e.Err }

// EPUBEntryError means an expected entry is missing from an EPUB archive.
type EPUBEntryError struct{ Path string }

func (e *EPUBEntryError) Error() string { return "EPUB 中找不到条目 " + e.Path }

// TOCRuleError means a TXT table-of-contents rule is invalid or failed to match.
type TOCRuleError struct{ Err error }

func (e *TOCRuleError) Error() string { return "TXT目录规则无效：" + e.Err.Error() }
func (e *TOCRuleError) Unwrap() error { return e.Err }
