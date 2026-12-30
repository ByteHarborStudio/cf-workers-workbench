export type PreflightEvent = {id: number; at: string; project: string; kind: string; status: string};
export type PublishEvent = {id: number; at: string; draft_id: string; event: string};

export const activityLabels = {
  publish: '隔离发布',
  preflight: '只读预检',
};

type ActivityKind = keyof typeof activityLabels;
export type ActivityFilter = ActivityKind | 'all';

export type ActivityEntry = {
  id: number;
  kind: ActivityKind;
  at: string;
  target: string;
  operation: string;
  code: string;
};

const publishLabels: Record<string, string> = {
  plan_created: '生成计划',
  confirmed: '确认操作',
  intent_create: '记录创建意图',
  intent_upload: '记录上传意图',
  intent_activate: '记录激活意图',
  upload_ack: '版本上传已确认',
  activation_ack: '激活应答已收到',
  active_observed: '控制面部署已核对',
  workers_dev_enabled: '已启用 workers.dev 地址',
  uncertain_create: '创建结果待核对',
  uncertain_upload: '上传结果待核对',
  uncertain_activate: '激活结果待核对',
  baseline_conflict: '部署基线冲突',
  rollback_target_conflict: '回滚目标冲突',
  upload_observed_cancelled: '查到上传记录，停止激活',
  create_rejected_absent: '创建被拒绝，已核对资源不存在',
  stopped_before_write: '写入前停止',
};

export function mergeActivity(preflight: PreflightEvent[], publish: PublishEvent[]): ActivityEntry[] {
  const entries: ActivityEntry[] = [
    ...preflight.map(({id, at, project, kind, status}): ActivityEntry => ({
      id,
      kind: 'preflight',
      at,
      target: project,
      operation: `${kind === 'preflight' ? '部署预检' : kind} · ${status === 'blocked' ? '写入阻断' : status}`,
      code: `${kind} ${status}`,
    })),
    ...publish.map(({id, at, draft_id, event}): ActivityEntry => ({
      id,
      kind: 'publish',
      at,
      target: draft_id,
      operation: Object.hasOwn(publishLabels, event) ? publishLabels[event] : event,
      code: event,
    })),
  ];

  // Both journals use SQLite UTC timestamps. IDs order rows within one journal.
  return entries.sort((a, b) => b.at.localeCompare(a.at) || a.kind.localeCompare(b.kind) || b.id - a.id);
}

export function filterActivity(entries: ActivityEntry[], kind: ActivityFilter, query: string): ActivityEntry[] {
  const search = query.trim().toLowerCase();
  return entries.filter(entry => (kind === 'all' || entry.kind === kind) &&
    [entry.target, entry.operation, entry.code].some(value => value.toLowerCase().includes(search)));
}

export function formatActivity(entries: ActivityEntry[]): string {
  return entries.map(entry =>
    `${entry.at} UTC\t${activityLabels[entry.kind]}\t${entry.target}\t${entry.operation}`,
  ).join('\n');
}
