// Settings → Security (password, 2FA, Home OS link, blocked IPs, devices, API tokens, sign out). Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  pw: { current: '', next: '', confirm: '', busy: false },
  sec: { data: null, pw: '', code: '', setup: null, codes: null, disablePw: '', disableCode: '', busy: false, tokName: '', tokPw: '', tokScope: 'backup', newToken: '', hosPw: '', hosCode: '' },

  // ---------- security: devices, 2FA, API tokens ----------
  async loadSecurity() {
    try { this.sec.data = await CBM_API('api/auth/security'); } catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  device(ua) {
    ua = ua || '';
    const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Mac OS X|Macintosh/.test(ua) ? 'Mac'
      : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : '';
    const br = /Edg\//.test(ua) ? 'Edge' : /CriOS|Chrome\//.test(ua) ? 'Chrome' : /FxiOS|Firefox\//.test(ua) ? 'Firefox' : /Safari\//.test(ua) ? 'Safari'
      : /HomeAssistant|Home Assistant/.test(ua) ? 'Home Assistant' : /curl|python|Go-http/i.test(ua) ? 'Script' : '';
    const label = [br, os].filter(Boolean).join(' · ') || this.t('unknownDevice');
    return /^Home OS · /.test(ua) ? 'Home OS · ' + label : label;
  },
  deviceIcon(ua) { return /iPhone|Android|iPad/.test(ua || '') ? 'i-phone' : 'i-computer'; },
  async revokeSession(s) {
    if (s.current) { if (!confirm(this.t('signOutThis'))) return; }
    try {
      const r = await CBM_API('api/auth/sessions/' + s.id, { method: 'DELETE' });
      if (r.self) { window.CBM_TOP_REPLACE('login'); return; }
      await this.loadSecurity(); this.showToast(this.t('sessRevoked'));
    } catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  async revokeOthers() {
    if (!confirm(this.t('signOutOthersConfirm'))) return;
    try { await CBM_API('api/auth/sessions/revoke-others', { method: 'POST' }); await this.loadSecurity(); this.showToast(this.t('sessRevoked')); }
    catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  async begin2fa() {
    this.sec.busy = true;
    try {
      this.sec.setup = await CBM_API('api/auth/2fa/begin', { method: 'POST', body: { password: this.sec.pw } });
      this.sec.pw = ''; this.sec.code = '';
      this.$nextTick(() => this.drawQr());
    } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.sec.busy = false; }
  },
  drawQr() {
    const el = document.getElementById('qr-box');
    if (!el || !this.sec.setup || typeof qrcode !== 'function') return;
    const q = qrcode(0, 'M'); q.addData(this.sec.setup.uri); q.make();
    const n = q.getModuleCount(), pad = 2;
    let d = '';
    for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (q.isDark(r, c)) d += `M${c + pad},${r + pad}h1v1h-1z`;
    el.innerHTML = `<svg viewBox="0 0 ${n + pad * 2} ${n + pad * 2}" shape-rendering="crispEdges" class="w-full h-full"><rect width="100%" height="100%" fill="#fff"/><path d="${d}" fill="#0f172a"/></svg>`;
  },
  secretGroups(s) { return (s || '').replace(/(.{4})/g, '$1 ').trim(); },
  async confirm2fa() {
    this.sec.busy = true;
    try {
      const r = await CBM_API('api/auth/2fa/confirm', { method: 'POST', body: { code: this.sec.code.replace(/\s/g, '') } });
      this.sec.codes = r.recovery_codes; this.sec.setup = null; this.sec.code = '';
      await this.loadSecurity(); this.showToast(this.t('tfaOn'));
    } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.sec.busy = false; }
  },
  async copyCodes() {
    try { await this.copyText(this.sec.codes.join('\n')); this.showToast(this.t('copied')); } catch (e) { this.showToast(this.t('copyFailed'), 'error'); }
  },
  async disable2fa() {
    this.sec.busy = true;
    try {
      await CBM_API('api/auth/2fa/disable', { method: 'POST', body: { password: this.sec.disablePw, code: this.sec.disableCode.replace(/\s/g, '') } });
      this.sec.disablePw = ''; this.sec.disableCode = ''; this.sec.codes = null;
      await this.loadSecurity(); this.showToast(this.t('tfaOff'));
    } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.sec.busy = false; }
  },
  async createHomeos() {
    if (this.sec.data?.homeos?.enabled && !confirm(this.t('hosReplaceConfirm'))) return;
    this.sec.busy = true;
    try {
      const r = await CBM_API('api/auth/homeos-link', { method: 'POST', body: { password: this.sec.hosPw } });
      this.sec.hosCode = r.code; this.sec.hosPw = '';
      await this.loadSecurity();
    } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.sec.busy = false; }
  },
  async removeHomeos() {
    if (this.data.auth && this.data.auth.mode !== 'disabled' && !this.sec.hosPw) { this.showToast(this.t('needAccountPw'), 'error'); return; }
    if (!confirm(this.t('hosRemoveConfirm'))) return;
    try {
      await CBM_API('api/auth/homeos-link', { method: 'DELETE', body: { password: this.sec.hosPw } });
      this.sec.hosPw = '';
      await this.loadSecurity();
    } catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  async createToken() {
    if (this.data.auth && this.data.auth.mode !== 'disabled' && !this.sec.tokPw) { this.showToast(this.t('needAccountPw'), 'error'); return; }
    try {
      const r = await CBM_API('api/auth/tokens', { method: 'POST', body: { name: this.sec.tokName.trim(), scope: this.sec.tokScope, password: this.sec.tokPw } });
      this.sec.newToken = r.token; this.sec.tokName = ''; this.sec.tokPw = '';
      await this.loadSecurity();
    } catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  async copyToken() {
    try { await this.copyText(this.sec.newToken); this.showToast(this.t('copied')); } catch (e) { this.showToast(this.t('copyFailed'), 'error'); }
  },
  async revokeToken(tk) {
    if (!confirm(this.t('tokRevokeConfirm') + ' "' + tk.name + '"?')) return;
    try { await CBM_API('api/auth/tokens/' + tk.id, { method: 'DELETE' }); await this.loadSecurity(); } catch (e) { this.showToast(this.errText(e), 'error'); }
  },
  curlExample() {
    const base = location.origin + location.pathname.replace(/settings$/, '');
    return `curl -X POST -H "Authorization: Bearer ${this.sec.newToken || 'cbm_…'}" ${base}api/backup/homeassistant`;
  },

  // ---------- account ----------
  async changePassword() {
    if (this.pw.next !== this.pw.confirm) { this.showToast(this.t('pwMismatch'), 'error'); return; }
    this.pw.busy = true;
    try {
      await CBM_API('api/auth/password', { method: 'POST', body: { current_password: this.pw.current, new_password: this.pw.next } });
      this.pw = { current: '', next: '', confirm: '', busy: false };
      this.showToast(this.t('pwChanged'));
    } catch (e) { this.showToast(e.code && this.t('err_' + e.code) !== 'err_' + e.code ? this.t('err_' + e.code) : e.message, 'error'); } finally { this.pw.busy = false; }
  },
  async logout() {
    try { await CBM_API('api/logout', { method: 'POST', noRedirect: true }); } catch (e) {}
    window.CBM_TOP_REPLACE('login');
  }
}));
