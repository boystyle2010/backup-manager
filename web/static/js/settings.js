/*
 * Settings page (separate page, iOS Settings style like AppManager): list -> sub pages (#policy, #cloud, …).
 * Server settings are edited as a draft (form) -> floating "N changes · Discard · Save" capsule.
 * Appearance is per device (localStorage cbm_ui) and applies immediately.
 * Page-specific state and methods: static/js/settings/*.js.
 */
const EDITABLE = ['backup_mode', 'retention_count', 'max_app_size_gb', 'min_free_ssd_gb', 'schedule_enabled', 'schedule',
  'excluded_auto_apps', 'ha_schedule_enabled', 'ha_schedule', 'ha_auto_clean', 'encryption_enabled', 'rclone_remote',
  'retention_mode', 'gfs_daily', 'gfs_weekly', 'gfs_monthly', 'cloud_retention_count', 'compression',
  'rclone_bwlimit', 'rclone_remote_2', 'verify_enabled', 'verify_schedule', 'verify_cloud', 'verify_extract',
  'notify_on', 'notify_lang', 'notify_telegram_chat', 'notify_ntfy_url'];
const NUMERIC = ['retention_count', 'max_app_size_gb', 'min_free_ssd_gb', 'gfs_daily', 'gfs_weekly', 'gfs_monthly', 'cloud_retention_count'];
// Write-only secrets: the server only says "<key>_set"; empty input = keep, "clear" = send "" (remove)
const SECRETS = ['notify_telegram_token', 'notify_ntfy_token', 'notify_discord_webhook', 'notify_webhook_url'];
// Device-only appearance settings (localStorage cbm_ui). Edited as a draft: previewed at once, stored with Save.
const UI_DEF = { theme: 'dark', accent: 'sky', text: 'm', radius: 'round', blur: 40, opacity: 10, icon: 'emerald', splash: true, zoom: false };
const UI_KEYS = Object.keys(UI_DEF);
// Server setting -> i18n key of its label (capsule details)
const KEY_LABEL = { backup_mode: 'backupMode', retention_count: 'retention', max_app_size_gb: 'maxAppSize', min_free_ssd_gb: 'minFree',
  schedule_enabled: 'autoSchedule', schedule: 'pg_schedule', excluded_auto_apps: 'pg_autoapps', encryption_enabled: 'pg_encryption',
  encryption_password: 'pg_encryption', rclone_remote: 'pg_cloud', rclone_remote_2: 'pg_cloud', rclone_bwlimit: 'pg_cloud',
  retention_mode: 'retentionTitle', gfs_daily: 'gfs_daily', gfs_weekly: 'gfs_weekly', gfs_monthly: 'gfs_monthly',
  cloud_retention_count: 'cloudRetention', compression: 'compression', verify_enabled: 'pg_verify', verify_schedule: 'pg_verify',
  verify_cloud: 'pg_verify', verify_extract: 'pg_verify', notify_on: 'pg_notify', notify_lang: 'pg_notify',
  notify_telegram_chat: 'pg_notify', notify_ntfy_url: 'pg_notify', ha_schedule_enabled: 'pg_schedule', ha_schedule: 'pg_schedule', ha_auto_clean: 'pg_schedule' };
const PAGES = ['home', 'policy', 'schedule', 'autoapps', 'encryption', 'verify', 'cloud', 'recovery', 'notify', 'history', 'appearance', 'security', 'about'];

// Each page's state and methods live in static/js/settings/<page>.js; they register here and are
// mixed into the component below (a key defined twice is a bug: tests/ui-check.mjs fails on it).
window.CBM_SETTINGS_PARTS = [];
window.CBM_SETTINGS_PART = (part) => window.CBM_SETTINGS_PARTS.push(part);

window.settingsPage = function () {
  return Object.assign(CBM_BASE(), {
    page: 'home',
    pageAt: 0,
    homeScroll: 0,
    saving: false,
    showPw: false,
    encAccountPw: '',
    data: { version: '', auth: { mode: 'stored', user: '', can_change_password: false }, containers: [], settings: {}, rclone: { configured: false, remotes: [] } },
    base: {},
    form: { excluded_auto_apps: [], encryption_password: '' },
    ui: {},
    uiBase: {},
    secrets: {}, clearSecrets: [],
    cap: { open: false, state: '', t: null },

    init() {
      const p = this.uiPrefs();
      this.uiBase = Object.fromEntries(UI_KEYS.map(k => [k, p[k] === undefined ? UI_DEF[k] : p[k]]));
      this.ui = { ...this.uiBase };
      this.embedInit();
      this.fromHash();
      // Sheet over the main page: it is loaded once and shown again on every open (fresh data, home page).
      if (window.CBM_IN_SHEET) window.CBM_SETTINGS_OPEN = (hash) => {
        history.replaceState(null, '', location.pathname + (hash ? '#' + hash : ''));
        this.pageAt = 0; this.fromHash(); window.scrollTo(0, 0); this.load();
      };
      window.addEventListener('hashchange', () => this.fromHash());
      window.addEventListener('popstate', () => this.fromHash());
      // A tap that opens a page must not also press what the new page shows under the finger
      // (iOS Safari can deliver it to the new page, e.g. "Daily / weekly / monthly" turned on by
      // itself when opening Policy): clicks right after a page change are dropped.
      document.addEventListener('click', (e) => {
        if (Date.now() - this.pageAt < 400 && !e.target.closest('[data-settings-nav]')) { e.preventDefault(); e.stopPropagation(); }
      }, true);
      window.addEventListener('beforeunload', (e) => { if (this.allChanged().length) { e.preventDefault(); e.returnValue = ''; } });
      this.load();
      if (!this.upd.busy) this.checkUpdate(false);   // cached on the server (6 h): shows "new version" on the About row
    },
    fromHash() {
      const p = location.hash.replace('#', '');
      const next = PAGES.includes(p) ? p : 'home';
      if (next !== this.page) this.pageAt = Date.now();
      this.page = next;
      if (this.page === 'cloud' && !this.rclone.path) this.rclone.path = '';
      if (this.page === 'about' && !this.upd.data && !this.upd.busy) this.checkUpdate(false);
      if (this.page === 'history') this.loadHistory();
      if (this.page === 'verify') this.loadVerify();
      if (this.page === 'security') this.loadSecurity();
    },
    goPage(p) {
      this.homeScroll = window.scrollY;
      // pushState (not location.hash) so each entry knows how deep it is: Close can then go
      // back to the main page in history, which Safari restores at once from its page cache.
      history.pushState({ cbmDepth: this.navDepth() + 1 }, '', '#' + p);
      this.fromHash();
      window.scrollTo(0, 0);
    },
    navDepth() { return (history.state && history.state.cbmDepth) || 0; },
    closeSettings() {
      if (window.CBM_IN_SHEET) {   // sheet over the main page: it slides out, nothing is reloaded
        if (this.allChanged().length && !confirm(this.t('discardConfirm'))) return;
        this.discardAll(true);
        try { window.parent.CBM_CLOSE_SETTINGS(); } catch (e) { location.href = './'; }
        return;
      }
      let fromMain = false;
      try { const r = new URL(document.referrer); fromMain = r.origin === location.origin && !/\/(settings|login)(\/|$)/.test(r.pathname); } catch (e) { /* no referrer */ }
      if (fromMain && history.length > 1) history.go(-(this.navDepth() + 1));
      else location.href = './';
    },
    settingsBack() {
      if (this.navDepth() > 0) history.back();
      else { history.replaceState(null, '', location.pathname + location.search); this.fromHash(); }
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
      this.secrets = Object.fromEntries(SECRETS.map(k => [k, '']));
      this.clearSecrets = [];
      this.sb = { schedule: this.cronParse(f.schedule), verify_schedule: this.cronParse(f.verify_schedule) };
    },
    norm(k, v) {
      if (k === 'excluded_auto_apps') return JSON.stringify([...(v || [])].sort());
      if (NUMERIC.includes(k)) return String(Number(v));
      return JSON.stringify(v ?? '');
    },
    changedKeys() {
      const keys = EDITABLE.filter(k => this.norm(k, this.form[k]) !== this.norm(k, this.base[k]));
      if (this.form.encryption_password) keys.push('encryption_password');
      for (const k of SECRETS) if (this.secrets[k] || this.clearSecrets.includes(k)) keys.push(k);
      return keys;
    },
    changes() { return this.changedKeys().length; },
    discard() { this.resetForm(); },
    async saveSettings(quiet) {
      const keys = this.changedKeys();
      if (!keys.length) return;
      const body = {};
      for (const k of keys) body[k] = SECRETS.includes(k) ? (this.secrets[k] || '') : this.form[k];
      for (const k of NUMERIC) if (k in body) body[k] = Number(body[k]);
      const enc = keys.includes('encryption_enabled') || keys.includes('encryption_password');
      if (enc && this.data.auth && this.data.auth.mode !== 'disabled') {
        if (!this.encAccountPw) { this.showToast(this.t('needAccountPw'), 'error'); return false; }
        body.password = this.encAccountPw;
      }
      this.saving = true;
      try {
        const out = await CBM_API('api/settings', { method: 'POST', body });
        this.data.settings = out.settings;
        this.encAccountPw = '';
        this.resetForm();
        if (!quiet) this.showToast(this.t('saved'));
        return true;
      } catch (e) { this.showToast(e.message, 'error'); return false; } finally { this.saving = false; }
    },

    // ---------- secrets (write-only) ----------
    secretState(k) {
      if (this.clearSecrets.includes(k)) return 'clear';
      if (this.secrets[k]) return 'new';
      return (this.data.settings || {})[k + '_set'] ? 'set' : 'none';
    },
    toggleClearSecret(k) {
      this.secrets[k] = '';
      this.clearSecrets = this.clearSecrets.includes(k) ? this.clearSecrets.filter(x => x !== k) : [...this.clearSecrets, k];
    },

    // ---------- unsaved-changes capsule (Home OS SaveBar): server settings + device appearance ----------
    allChanged() { return [...this.changedKeys(), ...this.uiChangedKeys().map(k => 'ui.' + k)]; },
    valText(k, v) {
      if (k.startsWith('ui.')) {
        const u = k.slice(3), pre = { theme: 'theme_', accent: 'acc_', text: 'txt_', radius: 'rad_', icon: 'ic_' }[u];
        if (pre) return this.t(pre + v);
        if (u === 'blur') return v + 'px';
        if (u === 'opacity') return v + '%';
        return this.t(v === false ? 'off' : 'on');
      }
      if (SECRETS.includes(k) || k === 'encryption_password') return v ? '••••' : '—';
      if (typeof v === 'boolean') return this.t(v ? 'on' : 'off');
      if (Array.isArray(v)) return String(v.length);
      if (k === 'backup_mode') return this.t('mode_' + v);
      if (k === 'schedule' || k === 'verify_schedule' || k === 'ha_schedule') return this.cronHuman(v);
      return v === '' || v == null ? '—' : String(v);
    },
    describeChange(k) {
      if (k.startsWith('ui.')) {
        const u = k.slice(3);
        const lab = { theme: 'theme', accent: 'accent', text: 'uiTextSize', radius: 'uiCorners', blur: 'uiGlass_blur', opacity: 'uiGlass_opacity', icon: 'appIcon', splash: 'splash', zoom: 'zoomAllow' }[u];
        return [this.t(lab), this.valText(k, this.uiBase[u]), this.valText(k, this.ui[u])];
      }
      const lab = KEY_LABEL[k] ? this.t(KEY_LABEL[k]) : (SECRETS.includes(k) ? this.t('pg_notify') : k);
      if (SECRETS.includes(k)) return [lab, this.data.settings && this.data.settings[k + '_set'] ? '••••' : '—', this.clearSecrets.includes(k) ? '—' : '••••'];
      return [lab, this.valText(k, k === 'encryption_password' ? '' : this.base[k]), this.valText(k, this.form[k])];
    },
    revertOne(k) {
      if (k.startsWith('ui.')) { const u = k.slice(3); this.ui[u] = this.uiBase[u]; this.applyUiDraft(); }
      else if (SECRETS.includes(k)) { this.secrets[k] = ''; this.clearSecrets = this.clearSecrets.filter(x => x !== k); }
      else if (k === 'encryption_password') this.form.encryption_password = '';
      else {
        this.form[k] = Array.isArray(this.base[k]) ? [...this.base[k]] : this.base[k];
        if (k === 'schedule' || k === 'verify_schedule') this.sb[k] = this.cronParse(this.form[k]);
      }
      if (!this.allChanged().length) this.cap.open = false;
    },
    discardAll() { this.resetForm(); this.ui = { ...this.uiBase }; this.applyUiDraft(); this.cap.open = false; },
    async saveAll() {
      const ui = this.uiChangedKeys().length;
      if (this.changedKeys().length && !(await this.saveSettings(true))) { this.cap.state = 'error'; return; }
      if (ui) { this.saveUiPrefs(Object.assign(this.uiPrefs(), this.ui)); this.uiBase = { ...this.ui }; }
      this.cap.open = false; this.cap.state = 'saved';
      clearTimeout(this.cap.t); this.cap.t = setTimeout(() => { this.cap.state = ''; }, 1800);
    },
    setIcon(id) { this.setUi('icon', id); },
    iconSrc(id) { return id && id !== 'emerald' ? 'static/icons/icon-' + id + '.png' : 'static/icon.png'; },
    glassFollowsHomeOS() { return document.documentElement.dataset.glassSrc === 'homeos'; },
    sliderPct(v, min, max) { return ((v - min) / (max - min) * 100).toFixed(1) + '%'; },
    resetUi() { this.ui = { ...UI_DEF }; this.applyUiDraft(); }
  }, ...window.CBM_SETTINGS_PARTS.map(part => part()));
};
