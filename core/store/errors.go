package store

import "errors"

// Sentinels for group validation errors shown to the user.
var (
	ErrNilGroup            = errors.New("分组为空")
	ErrGroupNameEmpty      = errors.New("分组名称不能为空")
	ErrGroupLimitReached   = errors.New("分组已达上限(63个)")
	ErrDeleteSystemGroup   = errors.New("不能删除系统分组")
	ErrOldGroupNameEmpty   = errors.New("原分组名称不能为空")
	ErrNewGroupNameInvalid = errors.New("新分组名称不能为空或包含分隔符")
)
