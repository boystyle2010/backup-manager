/* Sign-in page, also used for the first-run "create the admin account" step. */
window.loginPage = function () {
  return Object.assign(CBM_BASE(), {
    setup: false,
    username: 'admin',
    password: '',
    password2: '',
    remember: true,
    showPass: false,
    busy: false,
    error: '',
    blocked: false,      // this IP is blocked after repeated failed sign-ins: show the notice instead of the form
    tfa: false,          // second step: password accepted, 6-digit code (or recovery code) needed
    useRecovery: false,
    code: '',

    async init() {
      try {
        const st = await CBM_API('api/auth/status', { noRedirect: true });
        if (st.blocked) { this.blocked = true; return; }
        if (st.logged_in || st.mode === 'disabled') { this.go(); return; }
        this.setup = !!st.setup_required;
      } catch (e) {}
    },
    toggleLang() {
      this.lang = this.lang === 'vi' ? 'en' : 'vi';
      const p = this.uiPrefs(); p.lang = this.lang; localStorage.setItem('cbm_ui', JSON.stringify(p));
    },
    // Only same-app relative targets: "/x?y" -> "./x?y" (stays under Home OS' /proxy/<id>/ prefix, no open redirect)
    go() {
      let rd = new URLSearchParams(location.search).get('rd') || '/';
      if (!/^\/(?![\/\\])/.test(rd) || /^\/(api\/|login)/.test(rd)) rd = '/';
      location.replace('./' + rd.replace(/^\/+/, ''));
    },
    errText(e) {
      const k = 'err_' + (e.code || '');
      const s = this.t(k);
      return s !== k ? s : this.tr(e.message);
    },
    async submit() {
      this.error = '';
      if (this.setup && this.password !== this.password2) { this.error = this.t('pwMismatch'); return; }
      this.busy = true;
      try {
        if (this.setup) {
          await CBM_API('api/auth/setup', { method: 'POST', noRedirect: true, body: { username: this.username.trim(), password: this.password } });
        } else {
          await CBM_API('api/login', { method: 'POST', noRedirect: true,
            body: { username: this.username.trim(), password: this.password, remember: this.remember, code: this.tfa ? this.code.replace(/\s/g, '') : '' } });
        }
        this.go();
      } catch (e) {
        if (e.code === 'totp_required') {           // password was right: ask for the code, keep the password in memory
          this.tfa = true; this.code = '';
          this.$nextTick(() => { const el = document.getElementById('tfa-code'); if (el) el.focus(); });
          return;
        }
        if (e.code === 'ip_blocked') { this.blocked = true; this.password = ''; this.password2 = ''; this.code = ''; return; }
        if (e.code === 'totp_invalid') { this.error = this.errText(e); this.code = ''; return; }
        if (e.code === 'setup_required') this.setup = true;
        if (e.code === 'already_configured') this.setup = false;
        this.error = this.errText(e);
        this.password = ''; this.password2 = '';
        this.tfa = false;
      } finally { this.busy = false; }
    },
    backToPassword() { this.tfa = false; this.code = ''; this.password = ''; this.error = ''; }
  });
};
