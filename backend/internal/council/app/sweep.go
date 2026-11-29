package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
)

const (
	// sweepIdle 记录这么久没写过，才有资格被当成孤儿。开着的会每走一步（每位评审、修改员各一次）
	// 都写一次记录，单次发言上限 2 分钟，所以 2 分钟不写、而任务已经结束，只可能是开会的那一边没了。
	sweepIdle = 2 * time.Minute
	// sweepBatch 一轮最多收尾几场：孤儿本来就少，上限只是防一次扫太久。
	sweepBatch = 50
)

// Sweep 收尾「评审记录还挂着进行中、任务却已经结束」的孤儿，返回收尾了几场。
//
// 来源：开会的进程被杀掉，之后恢复扫描把任务判了失败（或用户取消了任务）而记录没人收尾。
// 不收尾的话，评审抽屉会永远显示「进行中」。
//
// 判孤儿要两个条件**同时**成立：记录已久没写；任务已是失败 / 取消（或已不存在）。
// 任务还在排队 / 进行的一概不碰 —— 那是正在开的会，或马上要接着开的会（执行器重试同一个任务时会续上）。
// 单场收尾失败（读任务出错、写库出错）不影响其余，错误合并后一起返回。
func (s *Service) Sweep(ctx context.Context) (int, error) {
	stale, err := s.store.Stale(ctx, sweepIdle, sweepBatch)
	if err != nil {
		return 0, err
	}
	var (
		closed int
		errs   []error
	)
	for i := range stale {
		run := &stale[i]
		status, msg, orphan, err := s.orphanEnd(ctx, run)
		if err != nil {
			errs = append(errs, fmt.Errorf("评审记录 %d：%w", run.ID, err))
			continue
		}
		if !orphan {
			continue
		}
		at := s.now()
		run.Status, run.Error, run.FinishedAt = status, msg, &at
		switch err := s.store.Save(ctx, run); {
		case err == nil:
			closed++
			s.log.Info("评审会孤儿已收尾", "runId", run.ID, "generationId", run.GenerationID, "status", status)
		case errors.Is(err, repo.ErrNotRunning):
			// 扫描的间隙里别处已经把它收尾了或续上了：不算。
		default:
			errs = append(errs, fmt.Errorf("评审记录 %d 收尾写库失败：%w", run.ID, err))
		}
	}
	return closed, errors.Join(errs...)
}

// orphanEnd 判断一场久没动静的会是不是孤儿；是的话给出该落的终态与原因。
func (s *Service) orphanEnd(ctx context.Context, run *domain.Run) (status domain.Status, msg string, orphan bool, err error) {
	info, err := s.gens.Info(ctx, run.GenerationID)
	switch {
	case errors.Is(err, ErrGenerationGone):
		return domain.StatusFailed, "任务已不存在，评审会没有开完", true, nil
	case err != nil:
		return "", "", false, err
	}
	switch info.Status {
	case gendomain.StatusCancelled:
		return domain.StatusCancelled, "任务已取消，评审会已停止", true, nil
	case gendomain.StatusFailed:
		return domain.StatusFailed, fmt.Sprintf("任务已失败，评审会没有开完（已开完 %d 轮）", doneRounds(run)), true, nil
	}
	return "", "", false, nil
}
