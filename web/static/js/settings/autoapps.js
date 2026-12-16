// Settings → Automatic backup → which apps (searchable list, scales to many containers). Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  aa: { q: '', f: 'all' },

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
  }
}));
