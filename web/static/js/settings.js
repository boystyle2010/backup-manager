/*
 * Settings page (separate page, iOS Settings style like AppManager): list -> sub pages (#policy, #cloud, …).
 * Server settings are edited as a draft (form) -> floating "N changes · Discard · Save" capsule.
 * Appearance is per device (localStorage cbm_ui) and applies immediately.
 */
const EDITABLE = ['backup_mode', 'retention_count', 'max_app_size_gb', 'min_free_ssd_gb', 'schedule_enabled', 'schedule',
  'excluded_auto_apps', 'ha_schedule_enabled', 'ha_schedule', 'ha_auto_clean', 'encryption_enabled', 'rclone_remote'];
const PAGES = ['home', 'policy', 'schedule', 'encryption', 'cloud', 'recovery', 'appearance', 'security', 'about'];

window.settingsPage = function () {
  return Object.assign(CBM_BASE(), {
    page: 'home',
    homeScroll: 0,
    saving: false,
    showPw: false,
    data: { version: '', auth: { mode: 'stored', user: '', can_change_password: false }, containers: [], settings: {}, rclone: { configured: false, remotes: [] } },
    base: {},
    form: { excluded_auto_apps: [], encryption_password: '' },
    rclone: { open: false, text: '', path: '' },
    rk: { pass: '', key: '', importPass: '', out: '', busy: false },
    pw: { current: '', next: '', confirm: '', busy: false },
    ui: {},
    accents: [
      { id: 'sky', hex: '#38bdf8' }, { id: 'violet', hex: '#8b5cf6' }, { id: 'pink', hex: '#ec4899' },
      { id: 'emerald', hex: '#10b981' }, { id: 'amber', hex: '#f59e0b' }
    ],

    init() {
      this.ui = Object.assign({ theme: 'dark', accent: 'sky' }, this.uiPrefs());
      this.embedInit();
      this.fromHash();
      window.addEventListener('hashchange', () => this.fromHash());
      window.addEventListener('beforeunload', (e) => { if (this.changes()) { e.preventDefault(); e.returnValue = ''; } });
      this.load();
    },
    fromHash() {
      const p = location.hash.replace('#', '');
      this.page = PAGES.includes(p) ? p : 'home';
      if (this.page === 'cloud' && !this.rclone.path) this.rclone.path = '';
    },
    goPage(p) {
      this.homeScroll = window.scrollY;
      location.hash = p;
      window.scrollTo(0, 0);
    },
    settingsBack() {
      history.length > 1 && location.hash ? history.back() : (location.hash = '');
      this.$nextTick(() => window.scrollTo(0, this.homeScroll));
    },
    pageTitle() { return this.page === 'home' ? this.t('settingsTitle') : this.t('pg_' + this.page); },

    async load() {
      try {
        const out = await CBM_API('api/overview');
        this.data = out;
        this.resetForm();
      } catch (e) { this.showToast(e.message, 'error'); }
    },
    resetForm() {
      const s = this.data.settings || {};
      const f = {};
      for (const k of EDITABLE) f[k] = Array.isArray(s[k]) ? [...s[k]] : s[k];
      f.excluded_auto_apps = f.excluded_auto_apps || [];
      f.encryption_password = '';
      this.base = JSON.parse(JSON.stringify(f));
      this.form = f;
    },
    norm(k, v) {
      if (k === 'excluded_auto_apps') return JSON.stringify([...(v || [])].sort());
      if (['retention_count', 'max_app_size_gb', 'min_free_ssd_gb'].includes(k)) return String(Number(v));
      return JSON.stringify(v ?? '');
    },
    changedKeys() {
      const keys = EDITABLE.filter(k => this.norm(k, this.form[k]) !== this.norm(k, this.base[k]));
      if (this.form.encryption_password) keys.push('encryption_password');
      return keys;
    },
    changes() { return this.changedKeys().length; },
    discard() { this.resetForm(); },
    async saveSettings() {
      const keys = this.changedKeys();
      if (!keys.length) return;
      const body = {};
      for (const k of keys) body[k] = this.form[k];
      for (const k of ['retention_count', 'max_app_size_gb', 'min_free_ssd_gb']) if (k in body) body[k] = Number(body[k]);
      this.saving = true;
      try {
        const out = await CBM_API('api/settings', { method: 'POST', body });
        this.data.settings = out.settings;
        this.resetForm();
        this.showToast(this.t('saved'));
      } catch (e) { this.showToast(e.message, 'error'); } finally { this.saving = false; }
    },
    toggleExcluded(name) {
      const ex = this.form.excluded_auto_apps;
      this.form.excluded_auto_apps = ex.includes(name) ? ex.filter(x => x !== name) : [...ex, name];
    },

    menu() {
      const s = this.data.settings || {};
      const dirty = (keys) => keys.some(k => this.changedKeys().includes(k));
      return {
        backup: [
          { id: 'policy', label: 'pg_policy', icon: 'i-sliders', cls: 'bg-gradient-to-br from-sky-400 to-blue-600', desc: this.t('mode_' + (s.backup_mode || 'local')), dot: dirty(['backup_mode', 'retention_count', 'max_app_size_gb', 'min_free_ssd_gb']) },
          { id: 'schedule', label: 'pg_schedule', icon: 'i-calendar', cls: 'bg-gradient-to-br from-emerald-400 to-emerald-600', desc: s.schedule_enabled ? s.schedule : this.t('off'), dot: dirty(['schedule_enabled', 'schedule', 'excluded_auto_apps', 'ha_schedule_enabled', 'ha_schedule', 'ha_auto_clean']) },
          { id: 'encryption', label: 'pg_encryption', icon: 'i-lock', cls: 'bg-gradient-to-br from-amber-400 to-orange-500', desc: s.encryption_enabled ? 'AES-256' : this.t('off'), dot: dirty(['encryption_enabled', 'encryption_password']) }
        ],
        cloud: [
          { id: 'cloud', label: 'pg_cloud', icon: 'i-cloud', cls: 'bg-gradient-to-br from-violet-400 to-fuchsia-500', desc: this.data.rclone.configured ? (this.data.rclone.remotes || []).join(', ') : this.t('notSet'), dot: dirty(['rclone_remote']) },
          { id: 'recovery', label: 'pg_recovery', icon: 'i-key', cls: 'bg-gradient-to-br from-indigo-400 to-indigo-600', desc: '' }
        ],
        general: [
          { id: 'appearance', label: 'pg_appearance', icon: 'i-palette', cls: 'bg-gradient-to-br from-pink-400 to-rose-500', desc: this.t('theme_' + (this.ui.theme || 'dark')) },
          { id: 'security', label: 'pg_security', icon: 'i-shield', cls: 'bg-gradient-to-br from-teal-400 to-teal-600', desc: this.data.auth.user || '' },
          { id: 'about', label: 'pg_about', icon: 'i-info', cls: 'bg-gradient-to-br from-slate-400 to-slate-600', desc: this.data.version ? 'v' + this.data.version : '' }
        ]
      };
    },

    // ---------- rclone ----------
    async toggleRcloneEditor() {
      this.rclone.open = !this.rclone.open;
      if (this.rclone.open) {
        try { const r = await CBM_API('api/rclone/config'); this.rclone.text = r.config_text; this.rclone.path = r.path; } catch (e) { this.showToast(e.message, 'error'); }
      } else { this.rclone.text = ''; }
    },
    async saveRclone() {
      try {
        const r = await CBM_API('api/rclone/config', { method: 'POST', body: { config_text: this.rclone.text } });
        this.data.rclone = { configured: r.remotes.length > 0, remotes: r.remotes };
        this.rclone.open = false; this.rclone.text = '';
        this.showToast(this.t('rcloneSaved'));
      } catch (e) { this.showToast(e.message, 'error'); }
    },

    // ---------- recovery key ----------
    async exportKey() {
      this.rk.busy = true; this.rk.out = '';
      try {
        const r = await CBM_API('api/recovery-key/export', { method: 'POST', body: { passphrase: this.rk.pass } });
        this.rk.pass = '';
        try { await this.copyText(r.recovery_key); this.showToast(this.t('keyCopied')); } catch (e) { this.rk.out = r.recovery_key; this.showToast(this.t('keyShown'), 'error'); }
      } catch (e) { this.showToast(e.message, 'error'); } finally { this.rk.busy = false; }
    },
    async importKey() {
      this.rk.busy = true;
      try {
        await CBM_API('api/recovery-key/import', { method: 'POST', body: { recovery_key: this.rk.key, passphrase: this.rk.importPass } });
        this.rk.key = ''; this.rk.importPass = '';
        this.showToast(this.t('keyRestored'));
        await this.load();
      } catch (e) { this.showToast(e.message, 'error'); } finally { this.rk.busy = false; }
    },

    // ---------- appearance (device) ----------
    setUi(k, v) { this.ui[k] = v; const p = this.uiPrefs(); p[k] = v; this.saveUiPrefs(p); },
    setLang(l) { this.lang = l; this.setUi('lang', l); document.documentElement.lang = l; },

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
      location.replace('login');
    }
  });
};
