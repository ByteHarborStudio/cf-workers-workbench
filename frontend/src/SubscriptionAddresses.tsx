export type AddressSet = {
  url: string;
  auto_url: string;
  mihomo_url: string;
  sing_box_url: string;
};

type Props = {addresses: AddressSet; busy: boolean; onCopy: (url: string, client: string) => void; showPrimary?: boolean};
type Address = {client: string; url: string};

function AddressRow({address, busy, onCopy}: {address: Address; busy: boolean; onCopy: Props['onCopy']}) {
  return <div className="subscription-address">
    <label>{address.client} 订阅地址<input readOnly value={address.url}/></label>
    <button type="button" className="secondary-button" disabled={busy}
      onClick={() => onCopy(address.url, address.client)}>复制 {address.client} 地址</button>
  </div>;
}

export default function SubscriptionAddresses({addresses, busy, onCopy, showPrimary = true}: Props) {
  const [primary, ...otherClients] = [
    {client: '自动识别', url: addresses.auto_url},
    {client: 'v2rayN', url: addresses.url},
    {client: 'Clash Meta / Mihomo', url: addresses.mihomo_url},
    {client: 'sing-box', url: addresses.sing_box_url},
  ].filter(({url}) => url);

  if (!primary) return null;
  return <>
    {showPrimary && <AddressRow address={primary} busy={busy} onCopy={onCopy}/>}
    {otherClients.length > 0 && <details className="workflow-details">
      <summary>按客户端查看地址</summary>
      {otherClients.map(address => <AddressRow key={address.client} address={address} busy={busy} onCopy={onCopy}/>)}
    </details>}
  </>;
}
