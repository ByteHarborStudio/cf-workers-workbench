import {useState, type ReactNode} from 'react';
import {version} from '../package.json';

export type SettingsPage = 'account' | 'preferences' | 'local' | 'activity' | 'update';
type Release = {version: string; notes: string; asset_name: string; available: boolean};
type UpdateAPI = {
  CheckSoftwareUpdate(): Promise<Release>;
  DownloadSoftwareUpdate(version: string): Promise<string>;
  OpenSoftwareReleases(): Promise<void>;
  OpenSoftwareUpdateFolder(): Promise<void>;
};

const tabs: {id: SettingsPage; label: string}[] = [
  {id: 'account', label: 'Cloudflare 账号'},
  {id: 'preferences', label: '复测与订阅'},
  {id: 'local', label: '运行诊断'},
  {id: 'activity', label: '任务日志'},
  {id: 'update', label: '软件更新'},
];

export function isSettingsPage(page: string): page is SettingsPage {
  return tabs.some(tab => tab.id === page);
}

export function SettingsMenu({page, navigate, busy, connected}: {
  page: SettingsPage;
  navigate: (page: SettingsPage) => void;
  busy: boolean;
  connected: boolean;
}) {
  return <nav className="workspace-index" aria-label="设置分类">
    <h2>设置</h2>
    {tabs.map(tab => <button type="button" key={tab.id} className="secondary-button index-item"
      aria-current={tab.id === page ? 'page' : undefined}
      disabled={busy || (tab.id === 'activity' && !connected)} onClick={() => navigate(tab.id)}>{tab.label}</button>)}
  </nav>;
}

export function SoftwareUpdate({busy, run}: {
  busy: boolean;
  run: (operation: () => Promise<void>) => Promise<void>;
}) {
  const [release, setRelease] = useState<Release>();
  const [download, setDownload] = useState('');
  const [message, setMessage] = useState('');
  const [checking, setChecking] = useState(false);
  const [downloading, setDownloading] = useState(false);

  function operate(task: (api: UpdateAPI) => Promise<void>) {
    void run(async () => {
      try {
        const api = (window as Window & {go?: {main?: {App?: UpdateAPI}}}).go?.main?.App;
        if (!api) throw new Error('桌面后端尚未就绪。');
        setMessage('');
        await task(api);
      } catch (error) {
        setMessage(error instanceof Error ? error.message : String(error));
      }
    });
  }

  return <>
    <h1>软件更新</h1>
    <section className="update-panel">
      <h2>云线匣 v{version}</h2>
      <div className="actions">
        <button disabled={busy} onClick={() => operate(async api => {
          setChecking(true);
          setRelease(undefined);
          setDownload('');
          try {
            setRelease(await api.CheckSoftwareUpdate());
          } finally {
            setChecking(false);
          }
        })}>{checking ? '正在检查…' : '检查软件更新'}</button>
        <button className="secondary-button" disabled={busy}
          onClick={() => operate(api => api.OpenSoftwareReleases())}>打开 GitHub 发布页</button>
      </div>
      {release && !release.available && <p role="status">当前已是最新正式版本。</p>}
      {release?.available && <>
        <h3>新版本 v{release.version}</h3>
        {release.notes && <details className="workflow-details"><summary>更新说明</summary>
          <div className="update-notes">{release.notes}</div>
        </details>}
        {release.asset_name ? <>
          <p>{release.asset_name}</p>
          <button disabled={busy} onClick={() => operate(async api => {
            setDownloading(true);
            try {
              setDownload(await api.DownloadSoftwareUpdate(release.version));
            } finally {
              setDownloading(false);
            }
          })}>{downloading ? '正在下载并校验…' : '下载更新'}</button>
        </> : <p>此版本暂未提供适合当前系统及处理器的更新包。</p>}
      </>}
      {download && <div className="result" role="status">
        <strong>更新包已下载并校验</strong>
        <p>{download}</p>
        <p>退出云线匣后，解压更新包并启动新版程序。使用便携模式时先保留原程序目录里的数据文件夹。</p>
        <button className="secondary-button" disabled={busy} onClick={() => operate(api => api.OpenSoftwareUpdateFolder())}>打开下载目录</button>
      </div>}
      {message && <p className="status" role="alert">{message}</p>}
    </section>
  </>;
}

export function PreferenceLinks({openSubscriptions, children}: {openSubscriptions: () => void; children: ReactNode}) {
  return <>{children}<section>
    <h2>订阅自动发布</h2>
    <p>连接跨设备订阅服务后，可以让定时复测自动发布通过的线路。</p>
    <button className="secondary-button" onClick={openSubscriptions}>管理订阅自动发布</button>
  </section></>;
}
