export function createPoller({ tick, visibility, setTimeout, clearTimeout }) {
  let timer = null, running = false, stopped = false;
  const clear = () => { clearTimeout(timer); timer = null; };
  const schedule = () => {
    if (!stopped && !visibility.hidden) timer = setTimeout(run, 5000);
  };
  async function run() {
    if (stopped || visibility.hidden || running) return;
    clear();
    running = true;
    try { await tick(); } catch {} finally { running = false; schedule(); }
  }
  const change = () => { clear(); if (!visibility.hidden) run(); };
  visibility.addEventListener('visibilitychange', change);
  schedule();
  return { stop() { stopped = true; clear(); visibility.removeEventListener('visibilitychange', change); } };
}
