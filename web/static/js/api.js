/*
 * Tiny JSON API client shared by every page.
 * - Relative URLs ("api/…") so the UI works at "/" and behind Home OS' proxy prefix "/proxy/<id>/".
 * - Every request sends X-CBM-CSRF: 1 (the server rejects state-changing calls without it).
 * - 401 -> go to the login page (relative, keeps the current page in ?rd=).
 */
(function () {
  function loginUrl() {
    return 'login?rd=' + encodeURIComponent('/' + location.pathname.split('/').pop() + location.search);
  }
  window.CBM_API = async function (path, opts) {
    opts = opts || {};
    var init = { method: opts.method || 'GET', headers: { 'X-CBM-CSRF': '1' }, credentials: 'same-origin' };
    if (opts.headers) {
      Object.keys(opts.headers).forEach(function (k) { init.headers[k] = opts.headers[k]; });
    }
    if (opts.body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(opts.body);
    }
    var res = await fetch(path.replace(/^\/+/, ''), init);
    if (res.status === 401 && !opts.noRedirect) {
      (window.CBM_TOP_REPLACE || location.replace.bind(location))(loginUrl());
      return new Promise(function () {});
    }
    var text = await res.text(), json = {};
    try { json = text ? JSON.parse(text) : {}; } catch (e) { if (!res.ok) throw new Error(text || ('HTTP ' + res.status)); }
    if (!res.ok) {
      var d = json.detail;
      var err = new Error(typeof d === 'string' ? d : (Array.isArray(d) ? (d[0] && d[0].msg) || 'Invalid input' : 'HTTP ' + res.status));
      err.status = res.status;
      err.code = typeof d === 'string' ? d : '';
      throw err;
    }
    return json;
  };
})();
