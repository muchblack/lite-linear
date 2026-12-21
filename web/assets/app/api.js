export function safeNext(value) {
  return typeof value === 'string' &&
    value.startsWith('/') &&
    !/^\/[\\/]/.test(value) &&
    !/[\u0000-\u0020\u007f]/.test(value)
    ? value
    : '/';
}

export function loginError(error) {
  if (error.status === 401) return '密碼錯誤，請再試一次';
  if (error.status === 429) return `登入次數過多，請於 ${error.retryAfter ?? '?'} 秒後再試`;
  return '登入失敗，請稍後重試';
}

export function createAPI({ fetch, location, navigate } = {}) {
  return async (path, options = {}) => {
    let response;
    try {
      response = await fetch(path, {
        ...options,
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', ...options.headers }
      });
    } catch {
      if (options.signal?.aborted) return { ok: false, aborted: true };
      return {
        ok: false,
        error: { status: 0, code: 'NETWORK_ERROR', message: '連線失敗，請重試' }
      };
    }
    let body = null;
    if (response.status !== 204) {
      try {
        body = await response.json();
      } catch {}
    }
    if (options.signal?.aborted) return { ok: false, aborted: true };
    if (response.ok) return { ok: true, status: response.status, ...body };
    if (response.status === 401 && path.startsWith('/api/')) {
      navigate('/login?next=' + encodeURIComponent(location.pathname + location.search));
    }
    return {
      ok: false,
      error: {
        status: response.status,
        code: body?.error?.code,
        message: body?.error?.message,
        details: body?.error?.details,
        retryAfter: response.headers.get('Retry-After')
      }
    };
  };
}
