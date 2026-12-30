export default {
  async fetch(request, env) {
    try {
      return await env.SUBSCRIPTION_SERVICE.fetch(request);
    } catch {
      return new Response(null, {status: 503, headers: {'Cache-Control': 'no-store'}});
    }
  },
};
