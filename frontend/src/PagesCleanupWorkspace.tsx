import {useEffect, useState} from 'react';
import type {ActionGate} from './actionGate';

type Project = {
  name: string;
  project_id: string;
  subdomain: string;
  created_on: string;
};

type API = {
  ListDemoPagesProjects(): Promise<Project[]>;
  DeleteDemoPagesProject(projectID: string, confirmed: boolean): Promise<void>;
};

type Props = {
  accountName: string;
  busy: boolean;
  gate: ActionGate;
  openAccount: () => void;
  openDeployment: () => void;
};

export default function PagesCleanupWorkspace({accountName, busy, gate, openAccount, openDeployment}: Props) {
  const [projects, setProjects] = useState<Project[]>();
  const [selected, setSelected] = useState<Project>();
  const [confirmed, setConfirmed] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');

  async function run(operation: (api: API) => Promise<void>) {
    const release = gate.acquire();
    if (!release) return;
    setMessage('');
    setError('');
    try {
      const api = (window as Window & {go?: {main?: {App?: API}}}).go?.main?.App;
      if (!api) throw new Error('桌面后端尚未就绪');
      await operation(api);
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      release();
    }
  }

  function select(project?: Project) {
    setSelected(project);
    setConfirmed(false);
  }

  function refresh() {
    return run(async api => {
      select();
      setProjects(undefined);
      setProjects(await api.ListDemoPagesProjects());
    });
  }

  useEffect(() => {
    if (accountName) void refresh();
  }, [accountName]);

  function remove(project: Project) {
    void run(async api => {
      select();
      try {
        await api.DeleteDemoPagesProject(project.project_id, confirmed);
      } catch (failure) {
        setProjects(undefined);
        throw failure;
      }
      setProjects(current => current?.filter(item => item.project_id !== project.project_id));
      setMessage(`已删除 ${project.name} 的云端部署。`);
    });
  }

  return <>
    <h1>清理部署</h1>
    {!accountName ? <section>
      <p>连接 Cloudflare 账号后可查看符合清理条件的 Pages 节点。</p>
      <button disabled={busy} onClick={openAccount}>连接 Cloudflare 账户</button>
    </section> : <section>
      <h2>Pages 节点</h2>
      <p>{accountName} · 仅显示可识别的独立 Pages 节点。</p>
      <div className="actions">
        <button className="secondary-button" disabled={busy} onClick={() => void refresh()}>刷新清理列表</button>
        <button className="secondary-button" disabled={busy} onClick={openDeployment}>返回部署节点</button>
      </div>
      {projects?.map(project => <div className="item" key={project.project_id}>
        <div>
          <strong>{project.name}</strong>
          <small className="sub">{project.subdomain}{project.created_on && ` · ${new Date(project.created_on).toLocaleString()}`}</small>
        </div>
        <button className="secondary-button" disabled={busy || selected?.project_id === project.project_id}
          onClick={() => select(project)}>清理此部署</button>
      </div>)}
      {projects?.length === 0 && <p>当前账号没有符合清理条件的 Pages 节点。</p>}
      {busy && <p role="status">正在核对 Cloudflare 项目…</p>}
      {selected && <div className="result node-removal" role="region" aria-label="确认清理部署">
        <h3>删除 {selected.name}？</h3>
        <p>项目及其部署会永久删除。已导入订阅里的对应线路会失效，需要在订阅中移除。</p>
        <label className="inline-check"><input type="checkbox" checked={confirmed} disabled={busy}
          onChange={event => setConfirmed(event.target.checked)}/> 确认删除这个 Pages 项目</label>
        <div className="actions">
          <button className="confirm-removal" disabled={busy || !confirmed} onClick={() => remove(selected)}>删除云端项目</button>
          <button className="secondary-button" disabled={busy} onClick={() => select()}>取消</button>
        </div>
      </div>}
      {message && <p className="status" role="status">{message}</p>}
      {error && <p className="pages-error" role="alert">{error}</p>}
    </section>}
  </>;
}
