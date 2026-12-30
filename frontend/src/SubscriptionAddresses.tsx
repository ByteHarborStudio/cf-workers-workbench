export type AddressSet = {
  url: string;
  auto_url: string;
  mihomo_url: string;
  sing_box_url: string;
};

type Props = {addresses: AddressSet; busy: boolean; onCopy: (url: string, client: string) => void};

export default function SubscriptionAddresses({addresses, busy, onCopy}: Props) {
  const clients = [
    {client: '自动识别', url: addresses.auto_url},
    {client: 'v2rayN', url: addresses.url},
    {client: 'Clash Meta / Mihomo', url: addresses.mihomo_url},
    {client: 'sing-box', url: addresses.sing_box_url},
  ];

  return clients.filter(({url}) => url).map(({client, url}) => <div className="subscription-address" key={client}>
    <label>{client} 订阅地址<input readOnly value={url}/></label>
    <button type="button" className="secondary-button" disabled={busy} onClick={() => onCopy(url, client)}>
      复制 {client} 地址
    </button>
  </div>);
}
