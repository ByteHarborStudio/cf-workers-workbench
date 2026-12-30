const adminPath = '/v1/admin/subscription';
const accessKey = /^[a-f0-9]{64}$/;
const requestID = /^[a-f0-9]{32}$/;
const downloadPath = /^\/subscription\/([a-f0-9]{64})(?:\/(auto|mihomo\.yaml|sing-box\.json))?$/;
const limit = 1_600_000;
const encoder = new TextEncoder();
const empty = {revision: 0, count: 0, access_key: '', published_at: '', request_id: '', mihomo: '', sing_box: ''};

function reply(status, body = null, fields = {}) {
  return new Response(body, {status, headers: {
    'Cache-Control': 'no-store',
    'X-Content-Type-Options': 'nosniff',
    'Referrer-Policy': 'no-referrer',
    ...fields,
  }});
}

function statusOf(state) {
  return reply(200, JSON.stringify({
    protocol: 'cfworkbench-subscription-v1',
    revision: state.revision,
    count: state.count,
    published_at: state.published_at,
    profiles: Boolean(state.mihomo && state.sing_box),
    access_key: state.access_key,
    request_id: state.request_id,
  }), {'Content-Type': 'application/json'});
}

function compareKeys(left, right) {
  return crypto.subtle.timingSafeEqual(left, right);
}

export async function serveWorker(request, env, timingSafeEqual = compareKeys) {
  const url = new URL(request.url);
  if (url.search || url.protocol !== 'https:') return reply(404);
  if (url.pathname === adminPath) {
    const authorization = request.headers.get('Authorization') ?? '';
    const supplied = authorization.startsWith('Bearer ') ? authorization.slice(7) : '';
    if (env.ADMIN_SECRET?.length !== 64 || supplied.length !== 64 ||
        !accessKey.test(env.ADMIN_SECRET) || !accessKey.test(supplied) ||
        !timingSafeEqual(encoder.encode(supplied), encoder.encode(env.ADMIN_SECRET))) return reply(404);
  } else if (!downloadPath.test(url.pathname)) {
    return reply(404);
  }
  try {
    return await env.SUBSCRIPTION.get(env.SUBSCRIPTION.idFromName('subscription-v1')).fetch(request);
  } catch {
    return reply(503);
  }
}

export async function serveSubscription(request, storage, timingSafeEqual = compareKeys) {
  const path = new URL(request.url).pathname;
  if (path !== adminPath) return serveDownload(request, storage, path, timingSafeEqual);
  if (request.method === 'GET') return statusOf(storage.kv.get('current') ?? empty);
  if (request.method !== 'POST') return reply(405, null, {Allow: 'GET, POST'});

  const input = await readAction(request);
  if (!input) return reply(400);
  return storage.transactionSync(() => {
    const current = storage.kv.get('current') ?? empty;
    if (current.request_id === input.request_id) return statusOf(current);
    if (input.expected_revision !== current.revision) return reply(409);
    if (input.operation !== 'publish' && current.count === 0) return reply(409);

    let next = {...current, revision: current.revision + 1, request_id: input.request_id};
    switch (input.operation) {
      case 'publish':
        next = {...next, ...input.profiles, published_at: new Date().toISOString()};
        if (!current.count) next.access_key = newKey();
        break;
      case 'revoke':
        next.access_key = '';
        break;
      case 'rotate':
        next.access_key = newKey();
        break;
    }
    storage.kv.put('current', next);
    return statusOf(next);
  });
}

function newKey() {
  const random = crypto.getRandomValues(new Uint8Array(32));
  return Array.from(random, byte => byte.toString(16).padStart(2, '0')).join('');
}

function serveDownload(request, storage, path, timingSafeEqual) {
  const match = downloadPath.exec(path);
  if (!match) return reply(404);
  const state = storage.kv.get('current') ?? empty;
  if (!state.access_key || !timingSafeEqual(encoder.encode(match[1]), encoder.encode(state.access_key))) return reply(404);
  if (request.method !== 'GET' && request.method !== 'HEAD') return reply(405, null, {Allow: 'GET, HEAD'});

  let format = match[2];
  const fields = {};
  if (format === 'auto') {
    fields.Vary = 'User-Agent';
    const agent = request.headers.get('User-Agent')?.toLowerCase() ?? '';
    if (/mihomo|clash/.test(agent)) format = 'mihomo.yaml';
    else if (/sing-box|singbox|sing_box/.test(agent)) format = 'sing-box.json';
    else format = undefined;
  }
  const [body, contentType] = format === 'mihomo.yaml' ? [state.mihomo, 'application/yaml; charset=utf-8']
    : format === 'sing-box.json' ? [state.sing_box, 'application/json']
    : [state.base64, 'text/plain; charset=utf-8'];
  if (!body) return reply(404, null, fields);
  return reply(200, request.method === 'HEAD' ? null : body, {
    ...fields, 'Content-Type': contentType, 'Content-Length': String(encoder.encode(body).length),
  });
}

async function readAction(request) {
  if (!request.body || request.headers.get('Content-Type')?.split(';')[0] !== 'application/json') return null;
  const reader = request.body.getReader();
  const decoder = new TextDecoder('utf-8', {fatal: true});
  let size = 0;
  let text = '';
  try {
    for (;;) {
      const {done, value} = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > limit) {
        await reader.cancel();
        return null;
      }
      text += decoder.decode(value, {stream: true});
    }
    const action = JSON.parse(text + decoder.decode());
    if (!action || !Number.isSafeInteger(action.expected_revision) || action.expected_revision < 0 ||
        typeof action.request_id !== 'string' || action.request_id.length !== 32 || !requestID.test(action.request_id)) return null;
    if (action.operation === 'publish') {
      const profiles = validate(action.profiles, decoder);
      return profiles ? {...action, profiles} : null;
    }
    return action.operation === 'revoke' || action.operation === 'rotate' ? action : null;
  } catch {
    return null;
  } finally {
    reader.releaseLock();
  }
}

function validate(profiles, decoder) {
  if (!profiles) return null;
  const {count, base64, mihomo, sing_box} = profiles;
  if (!Number.isInteger(count) || count < 1 || count > 200 || typeof base64 !== 'string' ||
      typeof mihomo !== 'string' || typeof sing_box !== 'string' || Boolean(mihomo) !== Boolean(sing_box)) return null;
  const links = decoder.decode(Uint8Array.from(atob(base64), char => char.charCodeAt(0))).trimEnd().split('\n');
  if (links.length !== count || !links.every(link => /^(vless|trojan):\/\/.+$/u.test(link))) return null;
  if (mihomo && (!/^proxies:\s*$/m.test(mihomo) || !Array.isArray(JSON.parse(sing_box)?.outbounds))) return null;
  return {count, base64, mihomo, sing_box};
}
