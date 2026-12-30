import test from 'node:test';
import assert from 'node:assert/strict';
import {timingSafeEqual} from 'node:crypto';
import {serveWorker, serveSubscription} from './subscription.mjs';

const secret = 'a'.repeat(64);
const admin = '/v1/admin/subscription';
const endpoint = 'https://subscriptions.example.test';

function harness() {
  const records = new Map();
  const kv = {get: key => records.get(key), put: (key, value) => records.set(key, value)};
  const storage = {
    kv,
    transactionSync(action) {return action();},
  };
  let worker = {fetch: request => serveSubscription(request, storage, timingSafeEqual)};
  const env = {ADMIN_SECRET: secret, SUBSCRIPTION: {idFromName: name => name, get: () => worker}};
  return {
    restartWorker() {worker = {fetch: request => serveSubscription(request, storage, timingSafeEqual)};},
    failWrite() {storage.kv = {get: key => records.get(key), put() {throw new Error('storage write failed');}};},
    recoverWrites() {storage.kv = kv;},
    send(path, options) {return serveWorker(new Request(endpoint + path, options), env, timingSafeEqual);},
  };
}

function profiles(name, translated = true) {
  return {
    count: 1,
    base64: Buffer.from(`trojan://fixture-only@${name}.example:443#测试 节点\n`).toString('base64'),
    mihomo: translated ? `proxies:\n  - name: ${name}\n` : '',
    sing_box: translated ? JSON.stringify({outbounds: [{tag: name}]}) : '',
  };
}

function change(operation, revision, nonce, configs) {
  return {
    method: 'POST',
    headers: {Authorization: `Bearer ${secret}`, 'Content-Type': 'application/json'},
    body: JSON.stringify({operation, expected_revision: revision, request_id: nonce.repeat(32), profiles: configs}),
  };
}

test('client addresses survive service restarts and rejected updates, then can be revoked or replaced', async () => {
  const worker = harness();
  const first = profiles('first');
  const second = profiles('second', false);
  assert.equal((await worker.send(admin)).status, 404);
  assert.equal((await worker.send(admin, change('publish', 0, '1', {...first, count: 2}))).status, 400);

  const initial = await (await worker.send(admin, change('publish', 0, '2', first))).json();
  assert.equal(initial.revision, 1);
  const address = `/subscription/${initial.access_key}`;
  assert.equal(await (await worker.send(address)).text(), first.base64);
  assert.equal(await (await worker.send(address + '/mihomo.yaml')).text(), first.mihomo);
  assert.equal(await (await worker.send(address + '/sing-box.json')).text(), first.sing_box);
  for (const [agent, expected] of [['v2rayN', first.base64], ['Clash.Meta', first.mihomo], ['sing-box', first.sing_box]]) {
    const response = await worker.send(address + '/auto', {headers: {'User-Agent': agent}});
    assert.equal(response.headers.get('Vary'), 'User-Agent');
    assert.equal(response.headers.get('Cache-Control'), 'no-store');
    assert.equal(await response.text(), expected);
  }
  assert.equal((await worker.send(address, {method: 'HEAD'})).status, 200);
  assert.equal((await worker.send(address, {method: 'POST'})).status, 405);
  assert.equal((await worker.send(address + '?preview=1')).status, 404);

  worker.restartWorker();
  assert.equal(await (await worker.send(address)).text(), first.base64);
  assert.equal((await worker.send(admin, change('publish', 0, '3', second))).status, 409);
  worker.failWrite();
  assert.equal((await worker.send(admin, change('publish', 1, '3', second))).status, 503);
  assert.equal(await (await worker.send(address)).text(), first.base64);
  worker.recoverWrites();

  const updated = await (await worker.send(admin, change('publish', 1, '4', second))).json();
  assert.equal(updated.access_key, initial.access_key);
  assert.equal(updated.revision, 2);
  assert.equal(await (await worker.send(address)).text(), second.base64);
  assert.equal((await worker.send(address + '/sing-box.json')).status, 404);

  const revoked = await (await worker.send(admin, change('revoke', 2, '5'))).json();
  assert.equal(revoked.access_key, '');
  assert.equal((await worker.send(address)).status, 404);
  const unpublishedAddress = await (await worker.send(admin, change('publish', 3, '6', first))).json();
  assert.equal(unpublishedAddress.access_key, '');
  const activeAgain = await (await worker.send(admin, change('rotate', 4, '7'))).json();
  assert.notEqual(activeAgain.access_key, initial.access_key);
  assert.equal((await worker.send(address)).status, 404);
  assert.equal(await (await worker.send(`/subscription/${activeAgain.access_key}`)).text(), first.base64);
});

test('concurrent updates from the same cloud revision commit once', async () => {
  const worker = harness();
  const requests = await Promise.all([
    worker.send(admin, change('publish', 0, '1', profiles('first'))),
    worker.send(admin, change('publish', 0, '2', profiles('second'))),
  ]);
  assert.deepEqual(requests.map(response => response.status).sort(), [200, 409]);
});
