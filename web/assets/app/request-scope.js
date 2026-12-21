export function createRequestScope({ request }) {
  const controllers = new Set();
  let aborted = false;
  const ignored = () => ({ ok: false, aborted: true });
  return {
    abort() { aborted = true; for (const controller of controllers) controller.abort(); },
    async request(path, options = {}) {
      if (aborted || options.signal?.aborted) return ignored();
      const controller = new AbortController();
      const cancel = () => controller.abort();
      controllers.add(controller);
      options.signal?.addEventListener('abort', cancel, { once: true });
      try {
        const result = await request(path, { ...options, signal: controller.signal });
        return controller.signal.aborted ? ignored() : result;
      } catch (error) {
        if (controller.signal.aborted) return ignored();
        throw error;
      } finally {
        controllers.delete(controller);
        options.signal?.removeEventListener('abort', cancel);
      }
    }
  };
}
