<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { onMount } from 'svelte';
  import { browser } from '$app/environment';
  import { authClient } from '$lib/auth-client';
  import ThemeToggle from '$lib/components/ThemeToggle.svelte';
  import {
    getFailedPasswordPolicyRules,
    isPasswordPolicyError,
    validatePasswordStrength
  } from '$lib/password-policy';

  export let data;

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';

  const defaults = {
    baseUrl: '',
    timezone: 'UTC',
    syncIntervalMinutes: 30,
    importRetentionDays: 30,
    autoMergeImports: false,
    enableUserRegistration: false,
    disableEmailPasswordLogin: false,
    enableCompanionUploads: true,
    enableInvidiousSync: true,
    enableTubeShelfSync: true,
    enableYouTubeImport: true,
    tubeShelfEndpoint: '',
    notes: '',
    oidcEnabled: false,
    oidcProviderId: 'oidc',
    oidcProviderName: 'OIDC',
    oidcDiscoveryUrl: '',
    oidcClientId: '',
    oidcClientSecret: '',
    oidcScopes: 'openid email profile',
    oidcPkce: true
  };

  let settings = { ...defaults };
  let status = 'idle';
  let message = '';
  let loading = true;
  let oidcLinking = false;
  let users = [];
  let usersLoading = true;
  let userMessage = '';
  let creatingUser = false;
  let showNewUserPasswordPolicy = false;
  let selfPasswordUpdating = false;
  let selfStatus = 'idle';
  let selfMessage = '';
  let newUser = {
    name: '',
    email: '',
    password: '',
    role: 'user'
  };
  let resetDrafts = {};
  let selfPassword = {
    currentPassword: '',
    newPassword: '',
    confirmPassword: ''
  };
  const session = authClient.useSession();
  $: currentUserId = $session?.data?.user?.id || null;
  $: currentUserEmail = $session?.data?.user?.email || 'user';
  $: isAdmin = Boolean(data?.isAdmin);
  const baseTabs = [{ id: 'account', label: 'Account & Security' }];
  const adminTabs = [
    { id: 'relay', label: 'Relay & Imports' },
    { id: 'connectors', label: 'Integrations' },
    { id: 'oidc', label: 'OIDC' },
    { id: 'users', label: 'Users' }
  ];
  const adminConfigTabIDs = ['relay', 'connectors', 'oidc'];
  let activeTab = 'account';
  $: tabs = isAdmin ? [...baseTabs, ...adminTabs] : baseTabs;
  $: if (!tabs.find((tab) => tab.id === activeTab)) {
    activeTab = tabs[0]?.id || 'account';
  }
  $: showConfigActions = isAdmin && adminConfigTabIDs.includes(activeTab);
  $: newUserPasswordRules = showNewUserPasswordPolicy
    ? getFailedPasswordPolicyRules(newUser.password)
    : [];

  const normalizePayload = (payload) => ({
    ...defaults,
    ...payload,
    syncIntervalMinutes: Number(payload?.syncIntervalMinutes ?? defaults.syncIntervalMinutes),
    importRetentionDays: Number(payload?.importRetentionDays ?? defaults.importRetentionDays)
  });

  const normalizeProviderId = (value) => (value || 'oidc').trim().toLowerCase().replace(/[^a-z0-9-_]/g, '-');

  $: providerId = normalizeProviderId(settings.oidcProviderId);
  $: callbackBase = settings.baseUrl || (browser ? window.location.origin : '');
  $: callbackUrl = callbackBase
    ? `${callbackBase.replace(/\/$/, '')}/api/auth/oauth2/callback/${providerId}`
    : '';
  $: oidcReady =
    settings.oidcEnabled &&
    settings.oidcDiscoveryUrl &&
    settings.oidcClientId &&
    settings.oidcClientSecret;
  $: if (!settings.oidcEnabled && settings.disableEmailPasswordLogin) {
    settings.disableEmailPasswordLogin = false;
  }

  const loadSettings = async () => {
    status = 'loading';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/admin/settings`);
      if (!res.ok) {
        throw new Error(`Load failed with ${res.status}`);
      }
      const payload = await res.json();
      settings = normalizePayload(payload);
    } catch (error) {
      message = error?.message || 'Failed to load settings.';
      status = 'error';
    } finally {
      loading = false;
      if (status === 'loading') {
        status = 'idle';
      }
    }
  };

  const saveSettings = async () => {
    status = 'saving';
    message = '';
    const payload = {
      ...settings,
      syncIntervalMinutes: Number(settings.syncIntervalMinutes),
      importRetentionDays: Number(settings.importRetentionDays)
    };

    try {
      const res = await fetch(`${apiBase}/api/admin/settings`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      const data = await res.json();
      if (!res.ok) {
        throw new Error(data?.error || 'Failed to save settings.');
      }
      settings = normalizePayload(data);
      status = 'success';
      message = 'Settings updated.';
    } catch (error) {
      status = 'error';
      message = error?.message || 'Failed to save settings.';
    }
  };

  const loadUsers = async () => {
    usersLoading = true;
    userMessage = '';
    try {
      const res = await fetch('/api/admin/users');
      if (!res.ok) {
        throw new Error(`Load failed with ${res.status}`);
      }
      const payload = await res.json();
      users = payload?.users ?? [];
    } catch (error) {
      userMessage = error?.message || 'Failed to load users.';
    } finally {
      usersLoading = false;
    }
  };

  const createUser = async () => {
    userMessage = '';
    if (!newUser.name || !newUser.email || !newUser.password) {
      userMessage = 'Name, email, and password are required.';
      return;
    }
    const passwordError = validatePasswordStrength(newUser.password);
    if (passwordError) {
      userMessage = passwordError;
      showNewUserPasswordPolicy = true;
      return;
    }
    showNewUserPasswordPolicy = false;

    creatingUser = true;
    try {
      const res = await fetch('/api/admin/users', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(newUser)
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to create user.');
      }
      userMessage = 'User created.';
      newUser = {
        name: '',
        email: '',
        password: '',
        role: 'user'
      };
      showNewUserPasswordPolicy = false;
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to create user.';
      if (isPasswordPolicyError(userMessage)) {
        showNewUserPasswordPolicy = true;
      }
    } finally {
      creatingUser = false;
    }
  };

  const revokeSessions = async (userId) => {
    userMessage = '';
    try {
      const res = await fetch(`/api/admin/users/${userId}/sessions`, { method: 'DELETE' });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to revoke sessions.');
      }
      userMessage = 'Sessions revoked.';
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to revoke sessions.';
    }
  };

  const setRole = async (userId, role) => {
    userMessage = '';
    try {
      const res = await fetch(`/api/admin/users/${userId}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action: 'set-role', role })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update role.');
      }
      userMessage = 'Role updated.';
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to update role.';
    }
  };

  const toggleDisabled = async (user) => {
    userMessage = '';
    try {
      const res = await fetch(`/api/admin/users/${user.id}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          action: 'set-disabled',
          disabled: !user.disabled,
          reason: !user.disabled ? 'Disabled by admin' : null
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update account state.');
      }
      userMessage = !user.disabled ? 'User disabled.' : 'User enabled.';
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to update account state.';
    }
  };

  const resetPassword = async (userId) => {
    userMessage = '';
    const password = (resetDrafts[userId] || '').trim();
    if (!password) {
      userMessage = 'Enter a new password first.';
      return;
    }

    try {
      const res = await fetch(`/api/admin/users/${userId}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action: 'reset-password', password })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to reset password.');
      }
      userMessage = 'Password reset. User sessions were revoked.';
      resetDrafts = { ...resetDrafts, [userId]: '' };
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to reset password.';
    }
  };

  const deleteUser = async (userId) => {
    if (!confirm('Delete this user permanently?')) {
      return;
    }
    userMessage = '';
    try {
      const res = await fetch(`/api/admin/users/${userId}`, { method: 'DELETE' });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to delete user.');
      }
      userMessage = 'User deleted.';
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to delete user.';
    }
  };

  const unlinkAccount = async (userId, accountId) => {
    userMessage = '';
    try {
      const res = await fetch(`/api/admin/users/${userId}/accounts/${accountId}`, {
        method: 'DELETE'
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to unlink account.');
      }
      userMessage = 'Account unlinked.';
      await loadUsers();
    } catch (error) {
      userMessage = error?.message || 'Failed to unlink account.';
    }
  };

  const changeMyPassword = async () => {
    selfMessage = '';
    selfStatus = 'idle';
    if (!selfPassword.currentPassword || !selfPassword.newPassword || !selfPassword.confirmPassword) {
      selfStatus = 'error';
      selfMessage = 'Fill in all password fields.';
      return;
    }
    if (selfPassword.newPassword !== selfPassword.confirmPassword) {
      selfStatus = 'error';
      selfMessage = 'New passwords do not match.';
      return;
    }

    selfPasswordUpdating = true;
    try {
      const res = await fetch('/api/user/password', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          currentPassword: selfPassword.currentPassword,
          newPassword: selfPassword.newPassword
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update password.');
      }
      selfStatus = 'success';
      selfMessage = 'Password updated. Other sessions were revoked.';
      selfPassword = {
        currentPassword: '',
        newPassword: '',
        confirmPassword: ''
      };
    } catch (error) {
      selfStatus = 'error';
      selfMessage = error?.message || 'Failed to update password.';
    } finally {
      selfPasswordUpdating = false;
    }
  };

  const formatDate = (value) => {
    if (!value) return '—';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return String(value);
    return date.toLocaleString();
  };

  const providerLabel = (providerId) => {
    if (providerId === 'credential') return 'Password';
    return providerId || 'provider';
  };

  const resetDefaults = () => {
    settings = { ...defaults };
    status = 'idle';
    message = 'Defaults restored. Save to apply.';
  };

  const linkOidcAccount = async () => {
    if (!settings.oidcEnabled) return;
    oidcLinking = true;
    message = '';
    status = 'idle';

    const { error } = await authClient.oauth2.link(
      {
        providerId,
        callbackURL: '/settings?linked=1'
      },
      {
        onError: (ctx) => {
          message = ctx.error?.message || 'OIDC link failed.';
          status = 'error';
        }
      }
    );

    if (error) {
      message = error.message || 'OIDC link failed.';
      status = 'error';
      oidcLinking = false;
    }
  };

  onMount(() => {
    if (isAdmin) {
      loadSettings();
      loadUsers();
      return;
    }
    loading = false;
    usersLoading = false;
  });
</script>

<div class="section-header">
  <div>
    <h1>Settings</h1>
    <p>{isAdmin ? 'Manage personal and relay settings in one place.' : 'Manage your account security.'}</p>
  </div>
  {#if showConfigActions}
    <div class="section-actions">
      <button type="button" class="btn ghost" on:click={resetDefaults} disabled={loading || status === 'saving'}>
        Reset defaults
      </button>
      <button type="button" class="btn primary" on:click={saveSettings} disabled={loading || status === 'saving'}>
        {status === 'saving' ? 'Saving…' : 'Save changes'}
      </button>
    </div>
  {/if}
</div>

<div class="settings-tabs" role="tablist" aria-label="Settings sections">
  {#each tabs as tab}
    <button
      type="button"
      role="tab"
      class={`settings-tab ${activeTab === tab.id ? 'active' : ''}`}
      aria-selected={activeTab === tab.id}
      on:click={() => (activeTab = tab.id)}
    >
      {tab.label}
    </button>
  {/each}
</div>

{#if showConfigActions && message}
  <div class={`notice ${status === 'success' ? 'notice--success' : ''}`}>{message}</div>
{/if}

{#if activeTab === 'account'}
  <div class="card">
    <span>Account</span>
    <h3>Password & security</h3>
    <p class="helper">Signed in as {currentUserEmail}. Updating your password revokes other active sessions.</p>
    {#if selfMessage}
      <div class={`notice ${selfStatus === 'success' ? 'notice--success' : ''}`}>{selfMessage}</div>
    {/if}
    <div class="user-create-grid">
      <label class="field">
        Current password
        <input type="password" bind:value={selfPassword.currentPassword} autocomplete="current-password" />
      </label>
      <label class="field">
        New password
        <input type="password" bind:value={selfPassword.newPassword} autocomplete="new-password" />
      </label>
      <label class="field">
        Confirm new password
        <input type="password" bind:value={selfPassword.confirmPassword} autocomplete="new-password" />
      </label>
    </div>
    <button type="button" class="btn primary" on:click={changeMyPassword} disabled={selfPasswordUpdating}>
      {selfPasswordUpdating ? 'Updating…' : 'Change my password'}
    </button>
  </div>
  <div class="card">
    <span>Appearance</span>
    <h3>Theme</h3>
    <label class="toggle">
      <div>
        <strong>Light / dark mode</strong>
        <small>Switch your interface theme.</small>
      </div>
      <ThemeToggle />
    </label>
  </div>
{/if}

{#if isAdmin && activeTab === 'relay'}
  <div class="card">
    <span>Relay</span>
    <h3>Core defaults</h3>
    <div class="form-grid">
      <label class="field">
        Base URL
        <input
          type="url"
          bind:value={settings.baseUrl}
          placeholder="https://subrelay.example.com"
        />
        <small class="helper">Used for callback links and sync previews.</small>
      </label>
      <label class="field">
        Timezone
        <input type="text" bind:value={settings.timezone} placeholder="UTC" />
        <small class="helper">Reporting and scheduled sync runs.</small>
      </label>
      <label class="field">
        Sync interval (minutes)
        <input
          type="number"
          min="5"
          max="1440"
          value={settings.syncIntervalMinutes}
          on:input={(event) => (settings.syncIntervalMinutes = Number(event.currentTarget.value))}
        />
        <small class="helper">How often SubRelay checks for updates.</small>
      </label>
      <label class="field">
        Import retention (days)
        <input
          type="number"
          min="1"
          max="365"
          value={settings.importRetentionDays}
          on:input={(event) => (settings.importRetentionDays = Number(event.currentTarget.value))}
        />
        <small class="helper">How long raw import files are kept.</small>
      </label>
    </div>
  </div>
{/if}

{#if isAdmin && activeTab === 'relay'}
  <div class="card">
    <span>Imports</span>
    <h3>Policy</h3>
    <div class="form-grid">
      <label class="toggle">
        <div>
          <strong>Auto-merge imports</strong>
          <small>Apply incoming subscriptions immediately.</small>
        </div>
        <input type="checkbox" bind:checked={settings.autoMergeImports} />
      </label>
      <label class="toggle">
        <div>
          <strong>Allow user self-registration</strong>
          <small>When off, only admins can create users from the Users tab.</small>
        </div>
        <input type="checkbox" bind:checked={settings.enableUserRegistration} />
      </label>
    </div>
  </div>
{/if}

{#if isAdmin && activeTab === 'connectors'}
  <div class="card">
    <span>Integrations</span>
    <h3>Global integration access</h3>
    <div class="form-grid">
      <label class="toggle">
        <div>
          <strong>Enable NewPipe integration</strong>
          <small>Users can configure companion uploads when enabled.</small>
        </div>
        <input type="checkbox" bind:checked={settings.enableCompanionUploads} />
      </label>
      <label class="toggle">
        <div>
          <strong>Enable Invidious integration</strong>
          <small>Users can configure Invidious pull and push when enabled.</small>
        </div>
        <input type="checkbox" bind:checked={settings.enableInvidiousSync} />
      </label>
      <label class="toggle">
        <div>
          <strong>Enable TubeShelf integration</strong>
          <small>Users can configure TubeShelf endpoint and sync settings when enabled.</small>
        </div>
        <input type="checkbox" bind:checked={settings.enableTubeShelfSync} />
      </label>
      <label class="toggle">
        <div>
          <strong>Enable YouTube import</strong>
          <small>Users can configure YouTube import when enabled.</small>
        </div>
        <input type="checkbox" bind:checked={settings.enableYouTubeImport} />
      </label>
    </div>
  </div>
{/if}

{#if isAdmin && activeTab === 'oidc'}
  <div class="card">
    <span>OIDC</span>
    <h3>Single sign-on</h3>
    <div class="form-grid">
      <label class="toggle">
        <div>
          <strong>Enable OIDC sign-in</strong>
          <small>Allow the admin to log in via an external identity provider.</small>
        </div>
        <input type="checkbox" bind:checked={settings.oidcEnabled} />
      </label>
      <label class="toggle">
        <div>
          <strong>Disable email/password login</strong>
          <small>Only applies while OIDC is enabled.</small>
        </div>
        <input
          type="checkbox"
          bind:checked={settings.disableEmailPasswordLogin}
          disabled={!settings.oidcEnabled}
        />
      </label>
      <label class="field">
        Provider ID
        <input
          type="text"
          bind:value={settings.oidcProviderId}
          placeholder="oidc"
        />
        <small class="helper">Used in callback URLs. Letters, numbers, dashes only.</small>
      </label>
      <label class="field">
        Provider name
        <input type="text" bind:value={settings.oidcProviderName} placeholder="OIDC" />
        <small class="helper">Shown on the login button.</small>
      </label>
      <label class="field">
        Discovery URL
        <input
          type="url"
          bind:value={settings.oidcDiscoveryUrl}
          placeholder="https://idp.example/.well-known/openid-configuration"
        />
        <small class="helper">Paste the provider’s OpenID configuration URL.</small>
      </label>
      <label class="field">
        Client ID
        <input type="text" bind:value={settings.oidcClientId} placeholder="client-id" />
      </label>
      <label class="field">
        Client secret
        <input
          type="password"
          name="oidc-client-secret"
          bind:value={settings.oidcClientSecret}
          placeholder="••••••••"
          autocomplete="off"
          data-lpignore="true"
          data-1p-ignore="true"
          data-bwignore="true"
        />
      </label>
      <label class="field">
        Scopes
        <input
          type="text"
          name="oidc-scopes"
          bind:value={settings.oidcScopes}
          placeholder="openid email profile"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          data-lpignore="true"
          data-1p-ignore="true"
          data-bwignore="true"
        />
        <small class="helper">Space or comma separated.</small>
      </label>
      <label class="toggle">
        <div>
          <strong>Use PKCE</strong>
          <small>Recommended for most OIDC providers.</small>
        </div>
        <input type="checkbox" bind:checked={settings.oidcPkce} />
      </label>
    </div>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Callback URL</strong>
          <small>
            {callbackUrl
              ? callbackUrl
              : 'Set the Base URL in Relay & Imports tab to see the callback URL.'}
          </small>
        </div>
        <span class="badge secondary">OIDC</span>
      </div>
    </div>
    <button
      type="button"
      class="btn ghost"
      on:click={linkOidcAccount}
      disabled={!oidcReady || oidcLinking}
    >
      {oidcLinking ? 'Linking…' : 'Link admin account'}
    </button>
  </div>
{/if}

{#if isAdmin && activeTab === 'users'}
  <div class="card">
    <span>Users</span>
    <h3>User management</h3>
    <p class="helper">
      Passwords are hashed and salted with a modern KDF before storage. Plaintext passwords are never persisted.
    </p>

    {#if userMessage}
      <div class="notice">{userMessage}</div>
    {/if}

    <div class="user-create-panel">
      <div class="user-create-panel__head">
        <strong>Create user</strong>
        <small>Add a local account with role-based access.</small>
      </div>
      <div class="user-create-grid">
        <label class="field">
          Name
          <input type="text" bind:value={newUser.name} placeholder="Display name" />
        </label>
        <label class="field">
          Email
          <input type="email" bind:value={newUser.email} placeholder="user@example.com" />
        </label>
        <label class="field">
          Initial password
          <input
            type="password"
            bind:value={newUser.password}
            placeholder="Strong password"
            aria-describedby={newUserPasswordRules.length ? 'admin-create-password-policy' : undefined}
          />
        </label>
        {#if newUserPasswordRules.length}
          <ul id="admin-create-password-policy" class="password-policy password-policy--issues">
            {#each newUserPasswordRules as rule}
              <li>{rule.label}</li>
            {/each}
          </ul>
        {/if}
        <label class="field">
          Role
          <select bind:value={newUser.role}>
            <option value="user">User</option>
            <option value="admin">Admin</option>
          </select>
        </label>
      </div>
      <div class="user-create-panel__actions">
        <button type="button" class="btn primary" on:click={createUser} disabled={creatingUser}>
          {creatingUser ? 'Creating…' : 'Create user'}
        </button>
      </div>
    </div>

    {#if usersLoading}
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Loading users…</strong>
            <small>Fetching accounts and sessions.</small>
          </div>
        </div>
      </div>
    {:else if users.length === 0}
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>No users found.</strong>
            <small>Create the admin account to continue.</small>
          </div>
        </div>
      </div>
    {:else}
      <div class="user-list">
        {#each users as user}
          <div class="user-card">
            <div class="user-card__header">
              <div class="user-card__identity">
                <span class="user-card__avatar">{(user.name || user.email || '?').trim().charAt(0).toUpperCase()}</span>
                <div>
                  <strong>{user.name || user.email}</strong>
                  <small>{user.email}</small>
                </div>
              </div>
              <div class="user-header-actions">
                <span class={`badge ${user.role === 'admin' ? 'secondary' : ''}`}>{user.role}</span>
                {#if user.disabled}
                  <span class="badge">Disabled</span>
                {/if}
              </div>
            </div>
            <div class="user-meta">
              <span>Created {formatDate(user.createdAt)}</span>
              <span>Updated {formatDate(user.updatedAt)}</span>
              <span>{user.sessions?.length ?? 0} active sessions</span>
            </div>
            <div class="user-actions">
              <button
                type="button"
                class="btn muted"
                on:click={() => setRole(user.id, user.role === 'admin' ? 'user' : 'admin')}
                disabled={user.id === currentUserId}
              >
                {user.role === 'admin' ? 'Demote to user' : 'Promote to admin'}
              </button>
              <button
                type="button"
                class="btn muted"
                on:click={() => toggleDisabled(user)}
                disabled={user.id === currentUserId}
              >
                {user.disabled ? 'Enable account' : 'Disable account'}
              </button>
              <button type="button" class="btn ghost" on:click={() => revokeSessions(user.id)}>
                Revoke sessions
              </button>
              <button
                type="button"
                class="btn muted quick-delete"
                on:click={() => deleteUser(user.id)}
                disabled={user.id === currentUserId}
              >
                Delete user
              </button>
            </div>
            <div class="user-reset-grid">
              <label class="field">
                Reset password
                <input
                  type="password"
                  value={resetDrafts[user.id] || ''}
                  on:input={(event) =>
                    (resetDrafts = { ...resetDrafts, [user.id]: event.currentTarget.value })}
                  placeholder="New password"
                />
              </label>
              <button type="button" class="btn ghost" on:click={() => resetPassword(user.id)}>
                Reset password
              </button>
            </div>
            <div class="account-grid">
              <div class="account-grid__head">
                <strong>Linked accounts</strong>
                <small>{(user.accounts?.length ?? 0)} provider(s)</small>
              </div>
              {#each user.accounts ?? [] as account}
                <div class="account-card">
                  <div class="account-meta">
                    <strong>{providerLabel(account.providerId)}</strong>
                    <small>{account.accountId}</small>
                  </div>
                  <button
                    type="button"
                    class="btn muted"
                    on:click={() => unlinkAccount(user.id, account.id)}
                    disabled={(user.accounts?.length ?? 0) <= 1}
                  >
                    Unlink
                  </button>
                </div>
              {/each}
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/if}
