import {useState} from 'react';
import {activityLabels, filterActivity, formatActivity, type ActivityEntry, type ActivityFilter} from './activityLog';

type Props = {
  entries: ActivityEntry[] | null;
  busy: boolean;
  onRefresh: () => void;
  onCopy: (text: string) => void;
};

export default function ActivityWorkspace({entries, busy, onRefresh, onCopy}: Props) {
  const [kind, setKind] = useState<ActivityFilter>('all');
  const [query, setQuery] = useState('');
  const visible = filterActivity(entries ?? [], kind, query);

  return <>
    <h1>任务日志</h1>
    <p>查看当前账户在本机记录的 Workers 操作。每类最多显示最近 100 条，时间为 UTC。</p>
    <section aria-label="任务记录">
      <div className="activity-toolbar">
        <label>记录类型
          <select value={kind} onChange={event => setKind(event.target.value as ActivityFilter)}>
            <option value="all">全部</option>
            <option value="publish">{activityLabels.publish}</option>
            <option value="preflight">{activityLabels.preflight}</option>
          </select>
        </label>
        <label>搜索记录
          <input type="search" value={query} placeholder="项目名称、草稿 ID 或操作状态" onChange={event => setQuery(event.target.value)}/>
        </label>
        <button type="button" disabled={busy} onClick={onRefresh}>刷新日志</button>
        <button type="button" className="secondary-button" disabled={busy || !visible.length} onClick={() => onCopy(formatActivity(visible))}>复制筛选结果</button>
      </div>
      {entries && <>
        {entries.length > 0 && visible.length > 0 && <p role="status">显示 {visible.length} 条，共 {entries.length} 条</p>}
        {visible.length > 0 ? <ul className="activity-list">
          {visible.map(entry => <li key={`${entry.kind}-${entry.id}`} className="item">
            <div>
              <strong>{entry.operation}</strong>
              <small className="sub">{entry.kind === 'publish' ? `草稿 ${entry.target}` : entry.target}</small>
            </div>
            <span>{activityLabels[entry.kind]}</span>
            <time className="activity-time" dateTime={`${entry.at.replace(' ', 'T')}Z`}>{entry.at} UTC</time>
          </li>)}
        </ul> : <p role="status">{entries.length ? '没有符合条件的记录。' : '当前账户暂无任务记录。'}</p>}
      </>}
    </section>
  </>;
}
