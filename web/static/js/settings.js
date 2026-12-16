/*
 * Settings page (separate page, iOS Settings style like AppManager): list -> sub pages (#policy, #cloud, …).
 * Server settings are edited as a draft (form) -> floating "N changes · Discard · Save" capsule.
 * Appearance is per device (localStorage cbm_ui) and applies immediately.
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
const UI_DEF = { theme: 'dark', accent: 'sky', text: 'm', radius: 'round', blur: 40, opacity: 10, icon: 'emerald', splash: true };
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
const HIST_KINDS = { backup: ['i-archive', 'from-sky-400 to-blue-600'], restore: ['i-restore', 'from-violet-400 to-fuchsia-500'],
  verify: ['i-check-circle', 'from-emerald-400 to-emerald-600'], cloud_sync: ['i-cloud-up', 'from-indigo-400 to-indigo-600'],
  cloud_pull: ['i-cloud-down', 'from-cyan-400 to-cyan-600'], security: ['i-shield', 'from-rose-400 to-rose-600'] };

window.settingsPage = function () {
  return Object.assign(CBM_BASE(), {
    page: 'home',
    pageAt: 0,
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
    uiBase: {},
    accents: [
      { id: 'sky', hex: '#38bdf8' }, { id: 'violet', hex: '#8b5cf6' }, { id: 'pink', hex: '#ec4899' },
      { id: 'emerald', hex: '#10b981' }, { id: 'amber', hex: '#f59e0b' }
    ],
    // Same options as AppManager Pro (Settings → Appearance)
    textSizes: [{ id: 's', px: 12 }, { id: 'm', px: 15 }, { id: 'l', px: 18 }, { id: 'xl', px: 21 }],
    radii: [{ id: 'round', card: 22, btn: 9999 }, { id: 'soft', card: 14, btn: 7 }, { id: 'crisp', card: 4, btn: 2 }],   // Home OS UI_STYLES
    glassSliders: [{ k: 'blur', min: 0, max: 64, unit: 'px' }, { k: 'opacity', min: 4, max: 30, unit: '%' }],
    upd: { busy: false, data: null, error: '' },
    secrets: {}, clearSecrets: [],
    sb: {},                                   // schedule builders (cron <-> simple form), per cron field
    hist: { items: [], kind: '', busy: false, open: '' },
    aa: { q: '', f: 'all' },
    cap: { open: false, state: '', t: null },
    vr: { report: null, busy: false },
    nt: { busy: false, results: null },
    ct: { 1: null, 2: null, busy: 0 },
    sec: { data: null, pw: '', code: '', setup: null, codes: null, disablePw: '', disableCode: '', busy: false, tokName: '', tokScope: 'backup', newToken: '', hosPw: '', hosCode: '' },
    icons: [{ id: 'emerald', c: ['#3ee39a', '#047857'] }, { id: 'sky', c: ['#7dd3fc', '#0369a1'] }, { id: 'violet', c: ['#c4b5fd', '#6d28d9'] },
      { id: 'sunset', c: ['#fdba74', '#e11d48'] }, { id: 'graphite', c: ['#94a3b8', '#1e293b'] }],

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
      this.saving = true;
      try {
        const out = await CBM_API('api/settings', { method: 'POST', body });
        this.data.settings = out.settings;
        this.resetForm();
        if (!quiet) this.showToast(this.t('saved'));
        return true;
      } catch (e) { this.showToast(e.message, 'error'); return false; } finally { this.saving = false; }
    },
    // ---------- automatic backup: which apps (list page with search, scales to many containers) ----------
    autoCount() { return this.data.containers.filter(c => !this.form.excluded_auto_apps.includes(c.name)).length; },
    autoSummary() {
      const total = this.data.containers.length, on = this.autoCount();
      if (!total) return this.t('noApps');
      if (on === total) return this.t('aaAllIncluded');
      if (!on) return this.t('aaNoneIncluded');
      const off = this.data.containers.filter(c => this.form.excluded_auto_apps.includes(c.name)).map(c => c.name);
      return this.t('aaExcept') + ' ' + (off.length > 2 ? off.slice(0, 2).join(', ') + ' +' + (off.length - 2) : off.join(', '));
    },
    aaMatch(c) {
      const q = this.aa.q.trim().toLowerCase();
      return !q || c.name.toLowerCase().includes(q) || (c.image || '').toLowerCase().includes(q);
    },
    aaCount(f) {
      const ex = this.form.excluded_auto_apps;
      return this.data.containers.filter(c => this.aaMatch(c) && (f === 'all' || (f === 'on') === !ex.includes(c.name))).length;
    },
    aaList() {
      const ex = this.form.excluded_auto_apps;
      return this.data.containers.filter(c => this.aaMatch(c) && (this.aa.f === 'all' || (this.aa.f === 'on') === !ex.includes(c.name)))
        .sort((a, b) => a.name.localeCompare(b.name));
    },
    aaSetAll(on) {
      const shown = this.data.containers.filter(c => this.aaMatch(c)).map(c => c.name);
      const ex = new Set(this.form.excluded_auto_apps);
      for (const n of shown) on ? ex.delete(n) : ex.add(n);
      this.form.excluded_auto_apps = [...ex];
    },
    tileStyle(name) { const c = CBM_ICON(name).c; return `background: linear-gradient(145deg, ${c[0]}, ${c[1]})`; },
    toggleExcluded(name) {
      const ex = this.form.excluded_auto_apps;
      this.form.excluded_auto_apps = ex.includes(name) ? ex.filter(x => x !== name) : [...ex, name];
    },

    menu() {
      const s = this.data.settings || {};
      const dirty = (keys) => keys.some(k => this.changedKeys().includes(k));
      return {
        backup: [
          { id: 'policy', label: 'pg_policy', icon: 'i-sliders', cls: 'bg-gradient-to-br from-sky-400 to-blue-600', desc: this.t('mode_' + (s.backup_mode || 'local')), dot: dirty(['backup_mode', 'retention_count', 'max_app_size_gb', 'min_free_ssd_gb', 'retention_mode', 'gfs_daily', 'gfs_weekly', 'gfs_monthly', 'cloud_retention_count', 'compression']) },
          { id: 'schedule', label: 'pg_schedule', icon: 'i-calendar', cls: 'bg-gradient-to-br from-emerald-400 to-emerald-600', desc: s.schedule_enabled ? this.cronHuman(s.schedule) : this.t('off'), dot: dirty(['schedule_enabled', 'schedule', 'excluded_auto_apps', 'ha_schedule_enabled', 'ha_schedule', 'ha_auto_clean']) },
          { id: 'encryption', label: 'pg_encryption', icon: 'i-lock', cls: 'bg-gradient-to-br from-amber-400 to-orange-500', desc: s.encryption_enabled ? 'AES-256' : this.t('off'), dot: dirty(['encryption_enabled', 'encryption_password']) }
        ],
        monitor: [
          { id: 'notify', label: 'pg_notify', icon: 'i-bell', cls: 'bg-gradient-to-br from-rose-400 to-red-500',
            desc: s.notify_on === 'off' || !(this.data.notify_channels || []).length ? this.t('off') : (this.data.notify_channels || []).map(c => this.t('ch_' + c)).join(', '),
            dot: dirty(['notify_on', 'notify_lang', 'notify_telegram_chat', 'notify_ntfy_url', ...SECRETS]) },
          { id: 'verify', label: 'pg_verify', icon: 'i-check-circle', cls: 'bg-gradient-to-br from-emerald-400 to-teal-600',
            desc: this.data.verify && this.data.verify.at ? (this.data.verify.problems ? this.data.verify.problems + ' ' + this.t('vProblems') : this.t('vAllOk')) : (s.verify_enabled ? this.t('on') : this.t('off')),
            warn: !!(this.data.verify && this.data.verify.problems), dot: dirty(['verify_enabled', 'verify_schedule', 'verify_cloud', 'verify_extract']) },
          { id: 'history', label: 'pg_history', icon: 'i-clock', cls: 'bg-gradient-to-br from-slate-400 to-slate-600', desc: '' }
        ],
        cloud: [
          { id: 'cloud', label: 'pg_cloud', icon: 'i-cloud', cls: 'bg-gradient-to-br from-violet-400 to-fuchsia-500', desc: this.data.rclone.configured ? (this.data.rclone.remotes || []).join(', ') : this.t('notSet'), dot: dirty(['rclone_remote', 'rclone_remote_2', 'rclone_bwlimit']) },
          { id: 'recovery', label: 'pg_recovery', icon: 'i-key', cls: 'bg-gradient-to-br from-indigo-400 to-indigo-600', desc: '' }
        ],
        general: [
          { id: 'appearance', label: 'pg_appearance', icon: 'i-palette', cls: 'bg-gradient-to-br from-pink-400 to-rose-500', desc: this.t('theme_' + (this.ui.theme || 'dark')), dot: this.uiChangedKeys().length > 0 },
          { id: 'security', label: 'pg_security', icon: 'i-shield', cls: 'bg-gradient-to-br from-teal-400 to-teal-600', desc: this.sec.data && this.sec.data.totp.enabled ? '2FA' : (this.data.auth.user || '') },
          { id: 'about', label: 'pg_about', icon: 'i-info', cls: 'bg-gradient-to-br from-slate-400 to-slate-600',
            desc: this.upd.data && this.upd.data.has_update ? this.t('updBadge') + ' v' + this.upd.data.latest : (this.data.version ? 'v' + this.data.version : ''),
            dot: !!(this.upd.data && this.upd.data.has_update) }
        ]
      };
    },

    // ---------- schedule builder: cron <-> {kind: daily|weekly|hours|custom, time, days[], n} ----------
    cronParse(expr) {
      const e = String(expr || '').trim().split(/\s+/);
      const out = { kind: 'custom', time: '03:00', days: [0], n: 12 };
      if (e.length !== 5) return out;
      const [mi, h, dom, mon, dow] = e;
      const num = (x, max) => /^\d{1,2}$/.test(x) && +x <= max;
      if (num(mi, 59) && num(h, 23) && dom === '*' && mon === '*') {
        out.time = String(h).padStart(2, '0') + ':' + String(mi).padStart(2, '0');
        if (dow === '*') { out.kind = 'daily'; return out; }
        if (/^[0-6](,[0-6])*$/.test(dow)) { out.kind = 'weekly'; out.days = [...new Set(dow.split(',').map(Number))].sort(); return out; }
      }
      let m;
      if (mi === '0' && (m = /^\*\/(\d{1,2})$/.exec(h)) && dom === '*' && mon === '*' && dow === '*' && [1, 2, 3, 4, 6, 8, 12].includes(+m[1])) {
        out.kind = 'hours'; out.n = +m[1]; return out;
      }
      return out;
    },
    cronBuild(b, fallback) {
      const [h, mi] = (b.time || '03:00').split(':').map(Number);
      if (b.kind === 'daily') return `${mi} ${h} * * *`;
      if (b.kind === 'weekly') return `${mi} ${h} * * ${(b.days.length ? [...b.days].sort() : [0]).join(',')}`;
      if (b.kind === 'hours') return `0 */${b.n} * * *`;
      return fallback;
    },
    sbSet(field, patch) {
      const b = Object.assign(this.sb[field], patch);
      if (b.kind === 'weekly' && !b.days.length) b.days = [0];
      this.form[field] = this.cronBuild(b, this.form[field]);
    },
    sbDay(field, d) {
      const b = this.sb[field];
      const days = b.days.includes(d) ? b.days.filter(x => x !== d) : [...b.days, d];
      if (days.length) this.sbSet(field, { days });
    },
    cronHuman(expr) {
      const b = this.cronParse(expr);
      if (b.kind === 'daily') return this.t('sbEveryDay') + ' ' + b.time;
      if (b.kind === 'hours') return this.t('sbEvery') + ' ' + b.n + 'h';
      if (b.kind === 'weekly') return (b.days.length === 7 ? this.t('sbEveryDay') : b.days.map(d => this.t('dow_' + d)).join(', ')) + ' ' + b.time;
      return expr || '';
    },
    // Next run as computed by the server scheduler (only meaningful for saved settings)
    nextRun(jobId, field) {
      if (field && this.changedKeys().some(k => k === field || k === field + '_enabled' || (field === 'schedule' && k === 'schedule_enabled'))) return this.t('sbAfterSave');
      const ts = (this.data.schedule_next || {})[jobId];
      return ts ? this.fmtWhen(ts) : '';
    },
    fmtWhen(ts) {
      const m = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2})/.exec(ts || '');
      if (!m) return ts || '';
      const d = new Date(+m[1], m[2] - 1, +m[3]), now = new Date();
      const day = x => new Date(x.getFullYear(), x.getMonth(), x.getDate());
      const diff = Math.round((d - day(now)) / 86400000);
      const hm = m[4] + ':' + m[5];
      if (diff === 0) return this.t('today') + ' ' + hm;
      if (diff === 1) return this.t('tomorrow') + ' ' + hm;
      return this.t('dow_' + d.getDay()) + ' ' + m[3] + '/' + m[2] + ' ' + hm;
    },
    epochRel(sec) {
      if (!sec) return '';
      const d = new Date(sec * 1000), p = n => String(n).padStart(2, '0');
      return this.relTime(`${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`);
    },
    dur(s) {
      s = Math.round(Number(s || 0));
      return s < 60 ? s + 's' : s < 3600 ? Math.floor(s / 60) + 'm ' + (s % 60) + 's' : Math.floor(s / 3600) + 'h ' + Math.floor(s % 3600 / 60) + 'm';
    },
    fmtBytes(b) {
      const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']; let i = 0; b = Number(b || 0);
      while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
      return (i ? b.toFixed(b >= 100 ? 0 : 1) : b) + ' ' + u[i];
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

    // ---------- notifications ----------
    async testNotify() {
      if (this.changes()) { this.showToast(this.t('saveFirst'), 'error'); return; }
      this.nt.busy = true; this.nt.results = null;
      try {
        const r = await CBM_API('api/notify/test', { method: 'POST' });
        this.nt.results = r.results;
        const bad = Object.values(r.results).filter(v => v !== 'ok').length;
        this.showToast(bad ? this.t('ntSomeFailed') : this.t('ntSent'), bad ? 'error' : 'success');
      } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.nt.busy = false; }
    },
    errText(e) { return e.code && this.t('err_' + e.code) !== 'err_' + e.code ? this.t('err_' + e.code) : e.message; },

    // ---------- verify ----------
    async loadVerify() {
      try { this.vr.report = await CBM_API('api/verify/report'); } catch (e) {}
    },
    async runVerify() {
      this.vr.busy = true;
      try {
        await CBM_API('api/verify/run', { method: 'POST' });
        for (let i = 0; i < 1200; i++) {
          await new Promise(r => setTimeout(r, 1500));
          const st = await CBM_API('api/task-status');
          if (!st.active) break;
        }
        await this.loadVerify();
        const ov = await CBM_API('api/overview'); this.data.verify = ov.verify;
        this.showToast(this.vr.report && this.vr.report.problems ? this.vr.report.problems + ' ' + this.t('vProblems') : this.t('vAllOk'), this.vr.report && this.vr.report.problems ? 'error' : 'success');
      } catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.vr.busy = false; }
    },
    vIssue(txt) { return CBM_I18N.verifyIssue(this.lang, txt); },

    // ---------- history ----------
    async loadHistory() {
      this.hist.busy = true;
      try { this.hist.items = (await CBM_API('api/history?limit=150' + (this.hist.kind ? '&kind=' + this.hist.kind : ''))).items; }
      catch (e) { this.showToast(this.errText(e), 'error'); } finally { this.hist.busy = false; }
    },
    setHistKind(k) { this.hist.kind = k; this.loadHistory(); },
    histIcon(kind) { return HIST_KINDS[kind] || ['i-info', 'from-slate-400 to-slate-600']; },
    histTitle(e) { return e.kind === 'security' ? this.t('sec_' + String(e.title || '').split(' ')[0]) : this.t('hk_' + e.kind); },
    histSub(e) {
      if (e.kind !== 'security') return this.histApps(e) || this.tr(e.detail);
      const ip = String(e.title || '').split(' ')[1] || '';
      return ip + (e.detail ? ' · ' + this.t('why_' + e.detail) : '');
    },
    async unblockIp(b, trust) {
      if (!confirm(this.t(trust ? 'trustConfirm' : 'unblockConfirm') + '\n' + b.ip)) return;
      try {
        await CBM_API('api/auth/blocked-ips/' + encodeURIComponent(b.ip) + (trust ? '?trust=true' : ''), { method: 'DELETE' });
        await this.loadSecurity(); this.showToast(this.t('ipUnblocked'));
      } catch (e) { this.showToast(this.errText(e), 'error'); }
    },
    epochTime(s) { return s ? new Date(s * 1000).toLocaleTimeString(this.lang === 'vi' ? 'vi-VN' : 'en-US', { hour: '2-digit', minute: '2-digit' }) : ''; },
    histApps(e) {
      const names = [...new Set((e.items || []).map(x => x.app).filter(x => x && x !== '*'))];
      return names.length > 3 ? names.slice(0, 3).join(', ') + ' +' + (names.length - 3) : names.join(', ');
    },
    async clearHistory() {
      if (!confirm(this.t('histClearConfirm'))) return;
      try { await CBM_API('api/history', { method: 'DELETE' }); this.hist.items = []; } catch (e) { this.showToast(this.errText(e), 'error'); }
    },

    // ---------- cloud test / quota ----------
    async testCloud(which) {
      if (this.changes()) { this.showToast(this.t('saveFirst'), 'error'); return; }
      this.ct.busy = which; this.ct[which] = null;
      try { this.ct[which] = await CBM_API('api/cloud/test', { method: 'POST', body: { which } }); }
      catch (e) { this.ct[which] = { ok: false, error: this.errText(e) }; } finally { this.ct.busy = 0; }
    },
    quotaPct(a) { return a && a.total ? Math.min(100, Math.round((a.used || 0) / a.total * 100)) : 0; },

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
      if (!confirm(this.t('hosRemoveConfirm'))) return;
      try { await CBM_API('api/auth/homeos-link', { method: 'DELETE' }); await this.loadSecurity(); } catch (e) { this.showToast(this.errText(e), 'error'); }
    },
    async createToken() {
      try {
        const r = await CBM_API('api/auth/tokens', { method: 'POST', body: { name: this.sec.tokName.trim(), scope: this.sec.tokScope } });
        this.sec.newToken = r.token; this.sec.tokName = '';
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
    setUi(k, v) { this.ui[k] = v; this.applyUiDraft(); },
    applyUiDraft() { window.CBM_APPLY_UI(Object.assign(this.uiPrefs(), this.ui)); },
    uiChanged(k) { return this.ui[k] !== this.uiBase[k]; },
    uiChangedKeys() { return UI_KEYS.filter(k => this.uiChanged(k)); },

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
        const lab = { theme: 'theme', accent: 'accent', text: 'uiTextSize', radius: 'uiCorners', blur: 'uiGlass_blur', opacity: 'uiGlass_opacity', icon: 'appIcon', splash: 'splash' }[u];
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
    resetUi() { this.ui = { ...UI_DEF }; this.applyUiDraft(); },

    // ---------- updates (GitHub releases, checked by the server) ----------
    async checkUpdate(force) {
      this.upd.busy = true; this.upd.error = '';
      try {
        this.upd.data = await CBM_API('api/update/check' + (force ? '?force=1' : ''));
        if (force) this.showToast(this.upd.data.has_update ? this.t('updAvailable') + ' v' + this.upd.data.latest : this.t('updLatest'));
      } catch (e) { this.upd.error = this.t('updFailed'); }
      finally { this.upd.busy = false; }
    },
    // Release notes are Markdown: turn them into plain blocks (heading / bullet / text) rendered with x-text (no HTML injection)
    updNotes() {
      const raw = (this.upd.data && this.upd.data.notes) || '';
      const clean = t => t.replace(/\*\*(.+?)\*\*/g, '$1').replace(/`([^`]*)`/g, '$1').replace(/(^|\s)[_*]([^_*]+)[_*](?=\s|$|[.,:;])/g, '$1$2')
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1').replace(/<[^>]*>/g, '').trim();
      const out = [];
      for (const line of raw.split(/\r?\n/)) {
        let m;
        if (!line.trim() || /^\s*(---+|\*\*\*+)\s*$/.test(line)) continue;
        if ((m = /^\s*#{1,6}\s+(.*)$/.exec(line))) out.push({ k: 'h', t: clean(m[1]) });
        else if ((m = /^\s*[-*+]\s+(.*)$/.exec(line))) out.push({ k: 'li', t: clean(m[1]) });
        else out.push({ k: 'p', t: clean(line) });
        if (out.length >= 60) break;
      }
      return out.filter(b => b.t);
    },
    updCheckedAgo() {
      const at = this.upd.data && this.upd.data.checked_at;
      if (!at) return '';
      const d = new Date(at * 1000), p = n => String(n).padStart(2, '0');
      return this.relTime(`${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`).toLowerCase();
    },

    setLang(l) { this.lang = l; const p = this.uiPrefs(); p.lang = l; localStorage.setItem('cbm_ui', JSON.stringify(p)); this.applyUiDraft(); document.documentElement.lang = l; },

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
  });
};
