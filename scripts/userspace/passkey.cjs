// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// A browser's virtual authenticator drives the real registration/step-up ceremony.
// With credentialFile, the passkey outlives the browser: a later run (after an upgrade, or on the
// server a backup was restored on) loads it and only steps up, as the person's own key would.
const { chromium } = require('@playwright/test');
const fs = require('node:fs');

// The page may report only these stages; anything else it sends is ignored.
const PAGE_STAGES = new Set(['confirm-password', 'register-options', 'credential-create', 'register',
  'authenticate-options', 'assertion', 'authenticate']);
const CLOSE_MS = 5000;

(async () => {
  const input = JSON.parse(fs.readFileSync(0, 'utf8'));
  // The stage is written before the step that can hang, so it survives the caller killing this process.
  // Fixed names only: browser errors can contain tokens and request payloads.
  const mark = name => fs.writeFileSync(input.stageFile, name);
  mark('launch');
  const browser = await chromium.launch({
    headless: true,
    executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE || undefined,
  });
  try {
    mark('new-page');
    const page = await browser.newPage();
    await page.exposeFunction('passkeyStage', name => { if (PAGE_STAGES.has(name)) mark(name); });
    mark('login');
    await page.goto(input.origin + '/login', { waitUntil: 'domcontentloaded' });
    mark('cdp');
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('WebAuthn.enable');
    const { authenticatorId } = (await cdp.send('WebAuthn.addVirtualAuthenticator', { options: {
      protocol: 'ctap2', transport: 'usb', hasResidentKey: true,
      hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true,
    } })) || {};
    const kept = input.credentialFile && fs.existsSync(input.credentialFile);
    if (kept) {
      mark('credential-add');
      await cdp.send('WebAuthn.addCredential',
        { authenticatorId, credential: JSON.parse(fs.readFileSync(input.credentialFile, 'utf8')) });
    }
    mark('evaluate');
    const result = await page.evaluate(async ({ token, tenant, password, register }) => {
      const authHeaders = { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token };
      const headers = { ...authHeaders, 'X-Olivares-Tenant': tenant };
      const post = async (url, body = {}, requestHeaders = headers) => {
        const response = await fetch(url,
          { method: 'POST', headers: requestHeaders, body: JSON.stringify(body) });
        const text = await response.text();
        let data = null;
        try { data = text ? JSON.parse(text) : null; } catch {}
        return { ok: response.ok, status: response.status, data };
      };
      const call = async (path, body = {}) => {
        const res = await post('/v1/auth/webauthn/' + path, body);
        if (!res.ok) throw new Error(path + ': HTTP ' + res.status);
        return res.data;
      };
      const confirmPassword = async () => {
        await window.passkeyStage('confirm-password');
        const res = await post('/v1/auth/confirm-password', { password }, authHeaders);
        if (!res.ok) throw new Error('confirm-password: HTTP ' + res.status);
      };
      const decode = value => Uint8Array.from(atob(value.replace(/-/g, '+').replace(/_/g, '/')),
        c => c.charCodeAt(0));
      const encode = value => btoa(String.fromCharCode(...new Uint8Array(value)))
        .replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
      const pack = credential => ({ id: credential.id, rawId: encode(credential.rawId),
        type: credential.type, clientExtensionResults: credential.getClientExtensionResults(),
        response: Object.fromEntries(['clientDataJSON', 'attestationObject', 'authenticatorData',
          'signature', 'userHandle'].filter(key => credential.response[key] != null)
          .map(key => [key, encode(credential.response[key])])) });
      if (register) {
        await window.passkeyStage('register-options');
        let res = await post('/v1/auth/webauthn/register/options');
        if (!res.ok && res.status === 403 && res.data?.error?.code === 'password_confirmation_required' && password) {
          await confirmPassword();
          await window.passkeyStage('register-options');
          res = await post('/v1/auth/webauthn/register/options');
        }
        if (!res.ok) throw new Error('register/options: HTTP ' + res.status);
        const creation = res.data.publicKey;
        creation.challenge = decode(creation.challenge);
        creation.user.id = decode(creation.user.id);
        for (const entry of creation.excludeCredentials || []) entry.id = decode(entry.id);
        await window.passkeyStage('credential-create');
        const created = await navigator.credentials.create({ publicKey: creation });
        await window.passkeyStage('register');
        await call('register', { name: 'Upgrade test key', credential: pack(created) });
      }
      await window.passkeyStage('authenticate-options');
      const assertion = (await call('authenticate/options')).publicKey;
      assertion.challenge = decode(assertion.challenge);
      for (const entry of assertion.allowCredentials || []) entry.id = decode(entry.id);
      await window.passkeyStage('assertion');
      const signed = await navigator.credentials.get({ publicKey: assertion });
      await window.passkeyStage('authenticate');
      return call('authenticate', { credential: pack(signed) });
    }, { token: input.token, tenant: input.tenant, password: input.password || '', register: !kept });
    if (result.aal !== 3) throw new Error('the verified ceremony did not elevate the session');
    if (input.credentialFile) {
      // The authenticator's own copy after the assertion: its signature counter is the one the server saw last.
      mark('credential-save');
      const saved = ((await cdp.send('WebAuthn.getCredentials', { authenticatorId })) || {}).credentials || [];
      if (saved.length !== 1) throw new Error('the authenticator holds no single passkey to keep');
      fs.writeFileSync(input.credentialFile, JSON.stringify(saved[0]), { mode: 0o600 });
    }
    process.stdout.write(JSON.stringify({ aal: result.aal }) + '\n');
    // Only a clean run reaches here: after a failure the stage file keeps the stage that failed.
    mark('browser-close');
  } finally {
    // A close that throws or hangs must not replace the error that is already being reported.
    await Promise.race([browser.close().catch(() => {}), new Promise(done => setTimeout(done, CLOSE_MS))]);
  }
})().catch(() => {
  process.exitCode = 1;
}).finally(() => process.exit());
