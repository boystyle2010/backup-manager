// Settings → Schedule (cron builder, next run). Mixed into settingsPage() (settings.js).
CBM_SETTINGS_PART(() => ({
  sb: {},                                   // schedule builders (cron <-> simple form), per cron field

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
  }
}));
