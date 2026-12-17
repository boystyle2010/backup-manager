// Settings → About (updates). Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  upd: { busy: false, data: null, error: '' },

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
  }
}));

// Settings → About: the rest of the page (same layout as OmniDrive Pro → About).
CBM_SETTINGS_PART(() => ({
  aboutUpdSub() {
    const u = this.upd.data;
    if (this.upd.busy && !u) return this.t('updChecking');
    if (this.upd.error && !u) return this.upd.error;
    if (!u) return this.t('aboutUpdCompare');
    if (!u.enabled) return this.t('updDisabled');
    if (u.has_update) return this.t('aboutUpdOut').replace('{v}', 'v' + u.latest);
    return this.t('aboutUpdLatest').replace('{v}', 'v' + (u.latest || u.current || '')) +
      (u.checked_at ? ' · ' + this.t('updChecked') + ' ' + this.updCheckedAgo() : '');
  },
  aboutPlatform() {
    return window.CBM_EMBED ? 'Docker · Home OS' : 'Docker';
  },
  lastStart() {
    try { const v = JSON.parse(localStorage.getItem('cbm_lt') || 'null'); return v && v.ready ? v : null; } catch (e) { return null; }
  },
  lastStartRows() {
    const s = this.lastStart();
    if (!s) return [];
    const ago = Math.max(0, Math.round((Date.now() - s.at) / 60000));
    const when = ago < 1 ? this.t('aboutJustNow') : ago < 60 ? this.t('aboutMinAgo').replace('{n}', ago)
      : this.t('aboutHoursAgo').replace('{n}', Math.round(ago / 60));
    const srv = s.wait + s.api, dl = Math.max(0, s.html - s.conn - s.wait), dev = Math.max(0, s.ready - s.html - s.api);
    return [
      { k: 'ready', icon: 'i-gauge', cls: s.ready > 1500 ? 'bg-gradient-to-br from-amber-400 to-orange-500' : 'bg-gradient-to-br from-emerald-400 to-emerald-600',
        title: this.t('aboutReady'), sub: this.t('aboutHow_' + s.how) + ' · ' + when, ms: s.ready },
      { k: 'conn', icon: 'i-globe', cls: 'bg-gradient-to-br from-sky-400 to-blue-600', title: this.t('aboutConn'),
        sub: this.t(s.reuse ? 'aboutConnReuse' : 'aboutConnNew'), ms: s.conn },
      { k: 'srv', icon: 'i-shield', cls: 'bg-gradient-to-br from-indigo-400 to-indigo-600', title: this.t('aboutServer'), sub: this.t('aboutServerSub'), ms: srv },
      { k: 'dl', icon: 'i-doc', cls: 'bg-gradient-to-br from-violet-400 to-purple-600', title: this.t('aboutDownload'), sub: '', ms: dl },
      { k: 'dev', icon: 'i-grid', cls: 'bg-gradient-to-br from-slate-400 to-slate-600', title: this.t('aboutDevice'), sub: this.t('aboutDeviceSub'), ms: dev }
    ];
  },
  aboutLinks() {
    const repo = 'https://github.com/boystyle2010/backup-manager';
    return [
      { k: 'src', href: repo, icon: 'i-code', cls: 'bg-gradient-to-br from-slate-400 to-slate-600', title: this.t('aboutSource'), sub: 'github.com/boystyle2010/backup-manager' },
      { k: 'log', href: repo + '/blob/main/CHANGELOG.md', icon: 'i-doc', cls: 'bg-gradient-to-br from-amber-400 to-orange-500', title: this.t('aboutWhatsNew'), sub: this.t('aboutWhatsNewSub') },
      { k: 'img', href: repo + '/pkgs/container/backup-manager', icon: 'i-cube', cls: 'bg-gradient-to-br from-indigo-400 to-indigo-600', title: this.t('aboutImage'), sub: 'ghcr.io/boystyle2010/backup-manager' },
      { k: 'bug', href: repo + '/issues', icon: 'i-bug', cls: 'bg-gradient-to-br from-rose-400 to-rose-600', title: this.t('aboutReport'), sub: this.t('aboutReportSub') }
    ];
  }
}));
