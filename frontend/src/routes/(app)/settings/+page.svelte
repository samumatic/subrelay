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
  let apiKeys = [];
  let apiKeysLoading = true;
  let apiKeyStatus = 'idle';
  let apiKeyMessage = '';
  let apiKeyName = '';
  let apiKeyCreating = false;
  let newlyCreatedAPIKey = '';
  let newUser = {
    name: '',
    email: '',
    password: '',
    role: 'user'
  };
  let showCreateUserForm = false;
  let userSearch = '';
  let userRoleFilter = 'all';
  let userStatusFilter = 'all';
  let userSearchTerm = '';
  let filteredUsers = [];
  let activeUserMenuId = null;
  let editingUserId = null;
  let editingUser = null;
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
  const baseTabs = [{ id: 'account', label: 'Account' }];
  const adminTabs = [
    { id: 'relay', label: 'Core' },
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
  $: userSearchTerm = userSearch.trim().toLowerCase();
  $: filteredUsers = users.filter((user) => {
    const roleMatch = userRoleFilter === 'all' || user.role === userRoleFilter;
    const statusMatch =
      userStatusFilter === 'all' ||
      (userStatusFilter === 'enabled' ? !user.disabled : Boolean(user.disabled));
    const searchSource = `${user.name || ''} ${user.email || ''}`.toLowerCase();
    const searchMatch = !userSearchTerm || searchSource.includes(userSearchTerm);
    return roleMatch && statusMatch && searchMatch;
  });
  $: if (activeUserMenuId && !users.some((user) => user.id === activeUserMenuId)) {
    activeUserMenuId = null;
  }
  $: if (editingUserId && !users.some((user) => user.id === editingUserId)) {
    editingUserId = null;
  }
  $: editingUser = users.find((user) => user.id === editingUserId) || null;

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
    ? `${callbackBase.replace(/\/$/, '')}/api/auth/callback/${providerId}`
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

  const loadAPIKeys = async () => {
    apiKeysLoading = true;
    apiKeyStatus = 'idle';
    apiKeyMessage = '';
    try {
      const res = await fetch('/api/user/api-keys');
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to load API keys.');
      }
      apiKeys = payload?.keys ?? [];
    } catch (error) {
      apiKeyStatus = 'error';
      apiKeyMessage = error?.message || 'Failed to load API keys.';
    } finally {
      apiKeysLoading = false;
    }
  };

  const createAPIKey = async () => {
    apiKeyCreating = true;
    apiKeyStatus = 'idle';
    apiKeyMessage = '';
    newlyCreatedAPIKey = '';
    try {
      const res = await fetch('/api/user/api-keys', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: apiKeyName })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to create API key.');
      }
      newlyCreatedAPIKey = payload?.apiKey || '';
      apiKeys = [payload?.key, ...apiKeys].filter(Boolean);
      apiKeyName = '';
      apiKeyStatus = 'success';
      apiKeyMessage = 'API key created. Copy it now. It will not be shown again.';
    } catch (error) {
      apiKeyStatus = 'error';
      apiKeyMessage = error?.message || 'Failed to create API key.';
    } finally {
      apiKeyCreating = false;
    }
  };

  const revokeAPIKey = async (keyId) => {
    apiKeyStatus = 'idle';
    apiKeyMessage = '';
    try {
      const res = await fetch(`/api/user/api-keys/${keyId}`, { method: 'DELETE' });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to revoke API key.');
      }
      apiKeys = apiKeys.map((key) =>
        key.id === keyId ? { ...key, active: false, revokedAt: new Date().toISOString() } : key
      );
      apiKeyStatus = 'success';
      apiKeyMessage = 'API key revoked.';
    } catch (error) {
      apiKeyStatus = 'error';
      apiKeyMessage = error?.message || 'Failed to revoke API key.';
    }
  };

  const copyAPIKey = async () => {
    if (!browser || !newlyCreatedAPIKey) return;
    try {
      await navigator.clipboard.writeText(newlyCreatedAPIKey);
      apiKeyStatus = 'success';
      apiKeyMessage = 'API key copied to clipboard.';
    } catch {
      apiKeyStatus = 'error';
      apiKeyMessage = 'Could not copy API key. Copy it manually.';
    }
  };

  const formatDate = (value) => {
    if (!value) return '—';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return String(value);
    return date.toLocaleString();
  };

  const userHandle = (user) => {
    const source = (user?.email || user?.name || 'user').toLowerCase();
    return source
      .split('@')[0]
      .replace(/[^a-z0-9._-]/g, '-')
      .replace(/-+/g, '-')
      .replace(/^-|-$/g, '') || 'user';
  };

  const userInitial = (user) => (user?.name || user?.email || '?').trim().charAt(0).toUpperCase();

  const toggleUserMenu = (userId) => {
    activeUserMenuId = activeUserMenuId === userId ? null : userId;
  };

  const openUserEditor = (userId) => {
    editingUserId = userId;
    showCreateUserForm = false;
    activeUserMenuId = null;
  };

  const closeUserEditor = () => {
    editingUserId = null;
    activeUserMenuId = null;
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

    const { error } = await authClient.linkSocial(
      {
        provider: providerId,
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
    loadAPIKeys();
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
  <div class="card">
    <span>Developer</span>
    <h3>API keys</h3>
    <p class="helper">Create personal API keys for external apps that sync with SubRelay.</p>
    {#if apiKeyMessage}
      <div class={`notice ${apiKeyStatus === 'success' ? 'notice--success' : ''}`}>{apiKeyMessage}</div>
    {/if}
    {#if newlyCreatedAPIKey}
      <div class="notice notice--success">
        <strong>New key (shown once)</strong>
        <code class="api-key-token">{newlyCreatedAPIKey}</code>
        <div class="api-key-actions">
          <button type="button" class="btn ghost" on:click={copyAPIKey}>Copy</button>
          <button type="button" class="btn ghost" on:click={() => (newlyCreatedAPIKey = '')}>Hide</button>
        </div>
      </div>
    {/if}
    <div class="user-create-grid">
      <label class="field">
        Key name
        <input
          type="text"
          bind:value={apiKeyName}
          placeholder="My integration"
          maxlength="80"
          autocomplete="off"
        />
        <small class="helper">Used only for identification in your account.</small>
      </label>
    </div>
    <button type="button" class="btn primary" on:click={createAPIKey} disabled={apiKeyCreating}>
      {apiKeyCreating ? 'Creating…' : 'Generate API key'}
    </button>
    <div class="list">
      {#if apiKeysLoading}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Loading API keys…</strong>
          </div>
        </div>
      {:else if apiKeys.length === 0}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>No API keys yet</strong>
            <small>Create one to use `Authorization: Bearer &lt;key&gt;` with the SubRelay API.</small>
          </div>
        </div>
      {:else}
        {#each apiKeys as key}
          <div class="list-item">
            <div class="list-item__meta">
              <strong>{key.name}</strong>
              <small>{key.keyPrefix} • Created {formatDate(key.createdAt)} • Last used {formatDate(key.lastUsedAt)}</small>
              {#if key.revokedAt}
                <small>Revoked {formatDate(key.revokedAt)}</small>
              {/if}
            </div>
            <div class="api-key-row-actions">
              <span class={`badge ${key.active ? 'secondary' : ''}`}>{key.active ? 'Active' : 'Revoked'}</span>
              {#if key.active}
                <button type="button" class="btn ghost" on:click={() => revokeAPIKey(key.id)}>Revoke</button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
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
              : 'Set the Base URL in Core tab to see the callback URL.'}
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
  {#if !editingUser}
    <div class="card user-create-shell">
      <div class="user-section-head">
        <div>
          <span>Users</span>
          <h3>Create user</h3>
          <p class="helper">Add local accounts and assign access role.</p>
        </div>
        <div class="user-create-cta">
          <button type="button" class="btn primary" on:click={() => (showCreateUserForm = !showCreateUserForm)}>
            {showCreateUserForm ? 'Hide form' : 'Add user'}
          </button>
          <button
            type="button"
            class="btn ghost user-chevron-btn"
            aria-label={showCreateUserForm ? 'Collapse create user form' : 'Expand create user form'}
            on:click={() => (showCreateUserForm = !showCreateUserForm)}
          >
            {showCreateUserForm ? '▴' : '▾'}
          </button>
        </div>
      </div>

      {#if showCreateUserForm}
        <div class="user-create-panel">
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
      {/if}
    </div>
  {/if}

  <div class="card user-manage-shell">
    <div class="user-section-head">
      <div>
        <span>Users</span>
        <h3>Manage users</h3>
      </div>
      <span class="pill">{filteredUsers.length} shown</span>
    </div>

    {#if userMessage}
      <div class="notice">{userMessage}</div>
    {/if}

    {#if editingUser}
      <div class="user-submenu-head">
        <button type="button" class="btn ghost integration-back" on:click={closeUserEditor}>
          ← Back
        </button>
      </div>
      <div class="user-detail-panel">
        <div class="user-submenu-title">
          <h3>{editingUser.name || editingUser.email}</h3>
          <p class="helper">{editingUser.email}</p>
        </div>

        <div class="user-detail-meta">
          <span class={`badge ${editingUser.role === 'admin' ? 'secondary' : ''}`}>{editingUser.role}</span>
          <span class={`user-state-pill ${editingUser.disabled ? 'disabled' : 'enabled'}`}>
            {editingUser.disabled ? 'Disabled' : 'Enabled'}
          </span>
          <span class="pill">{editingUser.sessions?.length ?? 0} sessions</span>
        </div>

        <div class="user-detail-grid">
          <label class="field">
            Reset password
            <input
              type="password"
              value={resetDrafts[editingUser.id] || ''}
              on:input={(event) =>
                (resetDrafts = { ...resetDrafts, [editingUser.id]: event.currentTarget.value })}
              placeholder="New password"
            />
          </label>
          <div class="user-detail-actions">
            <button type="button" class="btn ghost" on:click={() => resetPassword(editingUser.id)}>
              Reset password
            </button>
            {#if editingUser.role !== 'admin'}
              <button type="button" class="btn muted" on:click={() => setRole(editingUser.id, 'admin')}>
                Promote to admin
              </button>
            {/if}
            <button
              type="button"
              class="btn muted"
              on:click={() => toggleDisabled(editingUser)}
              disabled={editingUser.id === currentUserId}
            >
              {editingUser.disabled ? 'Enable account' : 'Disable account'}
            </button>
            <button type="button" class="btn ghost" on:click={() => revokeSessions(editingUser.id)}>
              Revoke sessions
            </button>
            <button
              type="button"
              class="btn muted quick-delete"
              on:click={() => deleteUser(editingUser.id)}
              disabled={editingUser.id === currentUserId}
            >
              Delete user
            </button>
          </div>
        </div>

        <div class="account-grid">
          <div class="account-grid__head">
            <strong>Linked accounts</strong>
            <small>{(editingUser.accounts?.length ?? 0)} provider(s)</small>
          </div>
          {#each editingUser.accounts ?? [] as account}
            <div class="account-card">
              <div class="account-meta">
                <strong>{providerLabel(account.providerId)}</strong>
                <small>{account.accountId}</small>
              </div>
              <button
                type="button"
                class="btn muted"
                on:click={() => unlinkAccount(editingUser.id, account.id)}
                disabled={(editingUser.accounts?.length ?? 0) <= 1}
              >
                Unlink
              </button>
            </div>
          {/each}
        </div>
      </div>
    {:else if usersLoading}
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
            <small>Create the first user account to continue.</small>
          </div>
        </div>
      </div>
    {:else}
      <div class="user-manage-toolbar">
        <label class="user-search">
          <input type="search" placeholder="Search users..." bind:value={userSearch} />
        </label>
        <label class="user-filter">
          <span>Role</span>
          <select bind:value={userRoleFilter}>
            <option value="all">All</option>
            <option value="admin">Admin</option>
            <option value="user">User</option>
          </select>
        </label>
        <label class="user-filter">
          <span>Status</span>
          <select bind:value={userStatusFilter}>
            <option value="all">All</option>
            <option value="enabled">Enabled</option>
            <option value="disabled">Disabled</option>
          </select>
        </label>
      </div>
      {#if filteredUsers.length === 0}
        <div class="list">
          <div class="list-item">
            <div class="list-item__meta">
              <strong>No users match your filters.</strong>
              <small>Try another search term or reset the filters.</small>
            </div>
          </div>
        </div>
      {:else}
        <div class="user-table-wrap">
          <table class="user-table">
            <thead>
              <tr>
                <th>Profile</th>
                <th>Name</th>
                <th>Email</th>
                <th>Username</th>
                <th>Role</th>
                <th>Status</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {#each filteredUsers as user (user.id)}
                <tr>
                  <td>
                    <span class="user-table__avatar">{userInitial(user)}</span>
                  </td>
                  <td>
                    <div class="user-table__identity">
                      <strong>{user.name || user.email}</strong>
                      <small>{user.sessions?.length ?? 0} sessions</small>
                    </div>
                  </td>
                  <td>{user.email}</td>
                  <td>{userHandle(user)}</td>
                  <td>
                    <span class={`badge ${user.role === 'admin' ? 'secondary' : ''}`}>{user.role}</span>
                  </td>
                  <td>
                    <span class={`user-state-pill ${user.disabled ? 'disabled' : 'enabled'}`}>
                      {user.disabled ? 'Disabled' : 'Enabled'}
                    </span>
                  </td>
                  <td class="user-table__actions">
                    <button
                      type="button"
                      class="btn ghost user-menu-trigger"
                      on:click={() => toggleUserMenu(user.id)}
                      aria-label={`Actions for ${user.email}`}
                    >
                      ⋯
                    </button>
                    {#if activeUserMenuId === user.id}
                      <div class="user-row-menu">
                        <button type="button" class="user-row-menu__item" on:click={() => openUserEditor(user.id)}>
                          Edit
                        </button>
                        {#if user.role !== 'admin'}
                          <button
                            type="button"
                            class="user-row-menu__item"
                            on:click={() => {
                              activeUserMenuId = null;
                              setRole(user.id, 'admin');
                            }}
                            disabled={user.id === currentUserId}
                          >
                            Promote
                          </button>
                        {/if}
                        <button
                          type="button"
                          class="user-row-menu__item"
                          on:click={() => {
                            activeUserMenuId = null;
                            toggleDisabled(user);
                          }}
                          disabled={user.id === currentUserId}
                        >
                          {user.disabled ? 'Enable' : 'Disable'}
                        </button>
                        <button
                          type="button"
                          class="user-row-menu__item"
                          on:click={() => {
                            activeUserMenuId = null;
                            revokeSessions(user.id);
                          }}
                        >
                          Revoke sessions
                        </button>
                        <button
                          type="button"
                          class="user-row-menu__item danger"
                          on:click={() => {
                            activeUserMenuId = null;
                            deleteUser(user.id);
                          }}
                          disabled={user.id === currentUserId}
                        >
                          Delete
                        </button>
                      </div>
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    {/if}
  </div>
{/if}
