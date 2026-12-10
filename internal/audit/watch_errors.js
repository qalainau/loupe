// Installed before the page scripts. Reports window "error" events (including "ResizeObserver loop ...") and
// unhandled promise rejections through the __loupeReportError binding, so they survive navigation.
(() => {
  if (window.__loupeWatchErrors) return;
  window.__loupeWatchErrors = true;
  const describe = (value) => {
    try { return String(value?.stack || value?.message || (typeof value === 'string' ? value : JSON.stringify(value)) || value); }
    catch { return '[unserializable rejection]'; }
  };
  const report = (type, message) => {
    try { window.__loupeReportError(JSON.stringify({ type, message: String(message).slice(0, 500) })); } catch {}
  };
  // Errors the page handled itself (preventDefault) are not counted. This listener runs first, so look after the others finished.
  const unlessHandled = (event, record) => setTimeout(() => event.defaultPrevented || record(), 0);
  window.addEventListener('error', (event) => unlessHandled(event, () => report('error', event.message || describe(event.error))));
  window.addEventListener('unhandledrejection', (event) => unlessHandled(event, () => report('unhandledrejection', describe(event.reason))));
})();
