package draft

import (
	"context"
	"errors"
)

func (s *Store) RemoveNode(ctx context.Context, id string, revision int64) error {
	if !idPattern.MatchString(id) || revision < 1 {
		return errors.New("无效节点草稿")
	}
	result, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO removed_node_drafts(id)
		SELECT id FROM drafts WHERE id=? AND revision=? AND instr(source,?)=1`, id, revision, nodeSourcePrefix)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("草稿已改变或已删除，请刷新节点列表")
	}
	return err
}

func (s *Store) RestoreNode(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return errors.New("无效节点草稿")
	}
	result, err := s.db.ExecContext(ctx, "DELETE FROM removed_node_drafts WHERE id=?", id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("该节点已经恢复或不在已删除列表")
	}
	return err
}
