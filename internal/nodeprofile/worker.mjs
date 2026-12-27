// CF Workers Workbench node v1
import { connect } from 'cloudflare:sockets';

const vlessDigest = '__NODE_VLESS_SHA256__';
const trojanDigest = '__NODE_TROJAN_SHA256__';
const vlessPath = '__NODE_VLESS_PATH__';
const trojanPath = '__NODE_TROJAN_PATH__';
const maxQueuedBytes = 1024 * 1024;
const maxHeaderBytes = 321; // Largest supported header with a domain address.

async function authorized(key, expected) {
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', key));
  let unequal = 0;
  for (let i = 0; i < digest.length; i++) {
    unequal |= digest[i] ^ Number.parseInt(expected.slice(2 * i, 2 * i + 2), 16);
  }
  return unequal === 0;
}

function readAddress(bytes, start, type) {
  let end = start;
  let hostname;
  switch (type) {
    case 'ipv4':
      end += 4;
      if (bytes.length < end) return null;
      hostname = bytes.subarray(start, end).join('.');
      break;
    case 'domain':
      if (bytes.length <= start) return null;
      end += 1 + bytes[start];
      if (bytes.length < end) return null;
      hostname = new TextDecoder().decode(bytes.subarray(start + 1, end));
      if (hostname.length > 253 || !hostname.split('.').every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label))) {
        throw new Error('Invalid hostname');
      }
      break;
    case 'ipv6': {
      end += 16;
      if (bytes.length < end) return null;
      const groups = [];
      for (let i = start; i < end; i += 2) groups.push((bytes[i] * 256 + bytes[i + 1]).toString(16));
      hostname = groups.join(':');
      break;
    }
    default:
      throw new Error('Unsupported address');
  }
  return { hostname, end };
}

// VLESS v0 without extensions. Trojan uses a SOCKS-style address and CRLF.
const vlessAddress = { 1: 'ipv4', 2: 'domain', 3: 'ipv6' };
const trojanAddress = { 1: 'ipv4', 3: 'domain', 4: 'ipv6' };

function readVless(bytes) {
  if (bytes.length < 22) return null;
  if (bytes[0] !== 0 || bytes[17] !== 0 || bytes[18] !== 1) throw new Error('Unsupported VLESS command');
  const address = readAddress(bytes, 22, vlessAddress[bytes[21]]);
  if (!address) return null;
  return { ...address, port: bytes[19] * 256 + bytes[20], credential: bytes.subarray(1, 17), verifier: vlessDigest, response: new Uint8Array([0, 0]) };
}

function readTrojan(bytes) {
  if (bytes.length < 60) return null;
  if (bytes[56] !== 13 || bytes[57] !== 10 || bytes[58] !== 1) throw new Error('Unsupported Trojan command');
  const address = readAddress(bytes, 60, trojanAddress[bytes[59]]);
  if (!address || bytes.length < address.end + 4) return null;
  const end = address.end;
  if (bytes[end + 2] !== 13 || bytes[end + 3] !== 10) throw new Error('Invalid Trojan header');
  return { hostname: address.hostname, port: bytes[end] * 256 + bytes[end + 1], end: end + 4, credential: bytes.subarray(0, 56), verifier: trojanDigest };
}

function serve(ws, readHeader) {
  let socket;
  let writer;
  let pending = new Uint8Array(0);
  let queue = Promise.resolve();
  let queuedBytes = 0;
  let ended = false;
  const openingTimeout = setTimeout(() => close(1008, 'Handshake timeout'), 10000);

  function close(code, reason) {
    if (ended) return;
    ended = true;
    clearTimeout(openingTimeout);
    if (socket) void socket.close().catch(() => {});
    if (ws.readyState === 1) ws.close(code, reason);
  }

  ws.binaryType = 'arraybuffer';
  ws.addEventListener('message', ({data}) => {
    const size = data instanceof ArrayBuffer ? data.byteLength : 0;
    if (ended) return;
    if (!size || queuedBytes + size > maxQueuedBytes) {
      close(1009, 'Invalid frame size');
      return;
    }
    queuedBytes += size;
    queue = queue.then(async () => {
      if (ended) return;
      const received = new Uint8Array(data);
      if (writer) {
        await writer.write(received);
        return;
      }
      const bytes = new Uint8Array(pending.length + received.length);
      bytes.set(pending);
      bytes.set(received, pending.length);
      const header = readHeader(bytes);
      if (!header) {
        if (bytes.length >= maxHeaderBytes) throw new Error('Incomplete header');
        pending = bytes;
        return;
      }
      if (!header.port || !await authorized(header.credential, header.verifier)) {
        close(1008, 'Unauthorized');
        return;
      }
      if (ended) return;

      // The Workers runtime enforces its outbound TCP destination policy.
      socket = connect({ hostname: header.hostname, port: header.port });
      void socket.closed.catch(() => close(1011, 'Upstream error'));
      await socket.opened;
      if (ended) return;
      clearTimeout(openingTimeout);
      writer = socket.writable.getWriter();
      pending = new Uint8Array(0);
      if (header.response) ws.send(header.response);
      void socket.readable.pipeTo(new WritableStream({
        write(chunk) {
          if (ended) throw new Error('Connection closed');
          ws.send(chunk);
        },
      })).then(() => close(1000, 'Upstream closed'), () => close(1011, 'Upstream error'));
      if (bytes.length > header.end) await writer.write(bytes.subarray(header.end));
    }).catch(() => close(1011, 'Connection error')).finally(() => { queuedBytes -= size; });
  });

  ws.addEventListener('close', () => close(1000, 'Client closed'));
  ws.addEventListener('error', () => close(1011, 'WebSocket error'));
  ws.accept();
}

export default {
  fetch(request) {
    const url = new URL(request.url);
    if (request.method === 'GET' && url.pathname === '/') {
      return new Response('CF Workers Workbench node endpoint', { headers: { 'cache-control': 'no-store' } });
    }
    const readHeader = url.pathname === vlessPath ? readVless : url.pathname === trojanPath ? readTrojan : null;
    if (request.method !== 'GET' || !readHeader) return new Response('Not found', { status: 404 });
    if (request.headers.get('Upgrade')?.toLowerCase() !== 'websocket') return new Response('WebSocket required', { status: 426 });
    const { 0: client, 1: server } = new WebSocketPair();
    serve(server, readHeader);
    return new Response(null, { status: 101, webSocket: client });
  },
};
