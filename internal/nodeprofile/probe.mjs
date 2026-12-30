// Workers Workbench native probe v1
const probeLimit = 1024 * 1024;
const probeWindowBudget = 16 * probeLimit;
const probeWindowMS = 60000;
const sampleBlock = new Uint8Array(32768);
let budgetExpires = 0;
let bytesReserved = 0;

async function checkWorkbenchProbe(request) {
  const value = request.headers.get('__PROBE_AUTH_HEADER__') ?? '';
  if (!/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value)) return false;
  const pieces = value.replaceAll('-', '').match(/../g);
  return authorized(Uint8Array.from(pieces, piece => Number.parseInt(piece, 16)), vlessDigest);
}

async function handleWorkbenchProbe(request, url) {
  const headers = { 'cache-control': 'no-store, no-transform' };
  if (request.method !== 'GET') return new Response(null, { status: 405, headers });
  if (!await checkWorkbenchProbe(request)) return new Response(null, { status: 403, headers });
  headers['__PROBE_HEADER__'] = '__PROBE_VERSION__';
  const requested = url.searchParams.get('bytes');
  if (requested === null) {
    headers['content-type'] = 'application/json';
    return new Response(JSON.stringify({ ready: true }), { headers });
  }
  if (!/^[1-9]\d{0,6}$/.test(requested) || Number(requested) > probeLimit) {
    return new Response(null, { status: 400, headers });
  }
  let remaining = Number(requested);
  const now = Date.now();
  if (now >= budgetExpires) {
    budgetExpires = now + probeWindowMS;
    bytesReserved = 0;
  }
  if (bytesReserved + remaining > probeWindowBudget) {
    headers['retry-after'] = String(Math.ceil((budgetExpires - now) / 1000));
    return new Response(null, { status: 429, headers });
  }
  bytesReserved += remaining;
  headers['content-type'] = 'application/octet-stream';
  return new Response(new ReadableStream({
    pull(controller) {
      if (remaining === 0) {
        controller.close();
        return;
      }
      const length = Math.min(remaining, sampleBlock.byteLength);
      controller.enqueue(sampleBlock.subarray(0, length));
      remaining -= length;
    },
  }), { headers });
}

export default {
  fetch(request) {
    const url = new URL(request.url);
    if (url.pathname === '__PROBE_PATH__') return handleWorkbenchProbe(request, url);
    return proxyHandler.fetch(request);
  },
};
