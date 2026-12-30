import {version} from '../package.json';

export default function AppBrand({subtitle = `Cloudflare · v${version}`}: {subtitle?: string}) {
  return <div className="app-brand">
    <img className="brand-mark" src="/brand/yunxianxia.png" alt="" width={38} height={38}/>
    <div><strong>云线匣</strong><small className="sub">{subtitle}</small></div>
  </div>;
}
