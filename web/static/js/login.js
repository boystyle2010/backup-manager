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

    async init() {
      try {
        const st = await CBM_API('api/auth/status', { noRedirect: true });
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
          await CBM_API('api/login', { method: 'POST', noRedirect: true, body: { username: this.username.trim(), password: this.password, remember: this.remember } });
        }
        this.go();
      } catch (e) {
        if (e.code === 'setup_required') this.setup = true;
        if (e.code === 'already_configured') this.setup = false;
        this.error = this.errText(e);
        this.password = ''; this.password2 = '';
      } finally { this.busy = false; }
    }
  });
};
