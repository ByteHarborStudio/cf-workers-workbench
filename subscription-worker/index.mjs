import {DurableObject} from 'cloudflare:workers';
import {serveWorker, serveSubscription} from './subscription.mjs';

export default {fetch: (request, env) => serveWorker(request, env)};

export class SubscriptionStore extends DurableObject {
  fetch(request) {
    return serveSubscription(request, this.ctx.storage);
  }
}
