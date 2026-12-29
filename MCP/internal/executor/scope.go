package executor

import (
	"context"
	"fmt"
	"time"

	"github.com/g726unknown/pdp/internal/recorder"
)

// ScopeInput 是 SetScope 的调用参数。
type ScopeInput struct {
	Name         string
	Scope        recorder.Scope
	BaseRevision int
}

// SetScopeResult 是 SetScope 的输出。
type SetScopeResult struct {
	Action   recorder.Action // set | not_present
	Revision int
	// Scope 是值拷贝回显；调用方改它动不了盘——盘只在 Update 的
	// 窗口内被写过。not_present 时为零值。
	Scope recorder.Scope
}

// SetScope 把备份范围判断写进清单存档（base_revision 乐观锁下）。
//
// 清单负责结构校验。执行层还负责本机 HOME 展开与存储目录边界。
// not_present 不是 error：action 原样返回，由 mcpserver 映射 not_found。
func (s *Service) SetScope(ctx context.Context, in ScopeInput) (SetScopeResult, error) {
	if in.Name == "" {
		return SetScopeResult{}, fmt.Errorf("%w: empty package name", ErrInvalidInput)
	}

	var act recorder.Action
	newList, err := s.rec.Update(ctx, in.BaseRevision, func(l *recorder.List) error {
		// 闭包捕获 act：RMW 回调的标准姿势（同 AddPackage）。
		// fn 的错误原样传出，Update 不包裹（recorder 既定契约）——
		// ErrConflict 与 ErrInvalidScope 都在信封层有归宿。
		var serr error
		act, serr = l.SetScope(in.Name, in.Scope, time.Now())
		if serr == nil && act == recorder.ActionSet {
			_, serr = s.translateScope(in.Name, in.Scope)
		}
		return serr
	})
	if err != nil {
		return SetScopeResult{}, err
	}

	res := SetScopeResult{Action: act, Revision: newList.Revision}
	if p := newList.Packages[in.Name]; p != nil && p.Config != nil {
		// 值拷贝回显（同 AddResult.Package 的快照口径）。
		res.Scope = *p.Config
	}
	return res, nil
}
