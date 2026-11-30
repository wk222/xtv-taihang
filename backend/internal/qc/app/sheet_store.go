package app

import (
	"bytes"
	"context"

	mediaapp "github.com/li904338203/xtv/backend/internal/media/app"
	mediadomain "github.com/li904338203/xtv/backend/internal/media/domain"
)

// MediaSheetStore 用媒体服务实现 SheetStore：联系表存成 purpose='qc_sheet' 的媒体对象。
// 不进素材库（那里只列 upload_reference）；删除与回收走计算式引用保护（qc 域的 MediaReferences）。
type MediaSheetStore struct{ svc *mediaapp.Service }

func NewMediaSheetStore(svc *mediaapp.Service) MediaSheetStore {
	return MediaSheetStore{svc: svc}
}

func (a MediaSheetStore) UploadSheet(ctx context.Context, workspaceID, userID int64, jpeg []byte) (int64, error) {
	up, err := a.svc.Upload(ctx, mediaapp.UploadInput{
		WorkspaceID:  workspaceID,
		UserID:       userID,
		Purpose:      "qc_sheet",
		DeclaredMIME: "image/jpeg",
		FileName:     "qc-sheet.jpg",
		Size:         int64(len(jpeg)),
		Body:         bytes.NewReader(jpeg),
		ExpectKind:   mediadomain.KindImage,
	})
	if err != nil {
		return 0, err
	}
	return up.ID, nil
}

func (a MediaSheetStore) ReleaseSheet(ctx context.Context, workspaceID, mediaID int64) error {
	return a.svc.Delete(ctx, workspaceID, mediaID)
}
