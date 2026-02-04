<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { onMount } from 'svelte';
  import { browser } from '$app/environment';
  import { authClient } from '$lib/auth-client';

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

  const defaults = {
    baseUrl: '',
    timezone: 'UTC',
    syncIntervalMinutes: 30,
    importRetentionDays: 30,
    autoMergeImports: false,
    enableCompanionUploads: true,
    enableYouTubeImport: true,
    invidiousInstance: '',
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
  let activeTab = 'general';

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
        callbackURL: '/admin?linked=1'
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
    loadSettings();
    loadUsers();
  });
</script>

<div class="section-header">
  <div>
    <h1>Admin Settings</h1>
    <p>Configure relay defaults, import policies, and connector endpoints.</p>
  </div>
  <div class="section-actions">
    <button type="button" class="btn ghost" on:click={resetDefaults} disabled={loading || status === 'saving'}>
      Reset defaults
    </button>
    <button type="button" class="btn primary" on:click={saveSettings} disabled={loading || status === 'saving'}>
      {status === 'saving' ? 'Saving…' : 'Save changes'}
    </button>
  </div>
</div>

{#if message}
  <div class={`notice ${status === 'success' ? 'notice--success' : ''}`}>{message}</div>
{/if}

<div class="tabs">
  <button
    type="button"
    class={`tab ${activeTab === 'general' ? 'tab--active' : ''}`}
    on:click={() => (activeTab = 'general')}
  >
    General
  </button>
  <button
    type="button"
    class={`tab ${activeTab === 'oidc' ? 'tab--active' : ''}`}
    on:click={() => (activeTab = 'oidc')}
  >
    OIDC
  </button>
  <button
    type="button"
    class={`tab ${activeTab === 'users' ? 'tab--active' : ''}`}
    on:click={() => (activeTab = 'users')}
  >
    Users
  </button>
</div>

{#if activeTab === 'general'}
  <div class="grid-3 admin-grid">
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
            <strong>Enable companion uploads</strong>
            <small>Allow mobile uploads from the companion view.</small>
          </div>
          <input type="checkbox" bind:checked={settings.enableCompanionUploads} />
        </label>
        <label class="toggle">
          <div>
            <strong>Enable YouTube import</strong>
            <small>Allow Takeout/OPML imports from YouTube.</small>
          </div>
          <input type="checkbox" bind:checked={settings.enableYouTubeImport} />
        </label>
      </div>
    </div>

    <div class="card">
      <span>Connectors</span>
      <h3>Default endpoints</h3>
      <div class="form-grid">
        <label class="field">
          Invidious instance
          <input
            type="url"
            bind:value={settings.invidiousInstance}
            placeholder="https://invidious.example"
          />
          <small class="helper">Preferred Invidious host for sync jobs.</small>
        </label>
        <label class="field">
          TubeShelf endpoint
          <input
            type="url"
            bind:value={settings.tubeShelfEndpoint}
            placeholder="https://tubeshelf.example/api"
          />
          <small class="helper">Used for TubeShelf bidirectional sync.</small>
        </label>
      </div>
    </div>
  </div>

  <div class="admin-grid">
    <div class="card">
      <span>Notes</span>
      <h3>Admin handoff</h3>
      <div class="form-grid">
        <label class="field">
          Change log / runbook
          <textarea bind:value={settings.notes} placeholder="Write operational notes here."></textarea>
          <small class="helper">Stored with the admin settings file.</small>
        </label>
      </div>
    </div>
  </div>
{:else if activeTab === 'oidc'}
  <div class="card admin-oidc-card">
    <span>OIDC</span>
    <h3>Single sign-on</h3>
    <div class="admin-oidc-body">
      <div class="form-grid">
        <label class="toggle">
          <div>
            <strong>Enable OIDC sign-in</strong>
            <small>Allow the admin to log in via an external identity provider.</small>
          </div>
          <input type="checkbox" bind:checked={settings.oidcEnabled} />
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
          <input type="password" bind:value={settings.oidcClientSecret} placeholder="••••••••" />
        </label>
        <label class="field">
          Scopes
          <input
            type="text"
            bind:value={settings.oidcScopes}
            placeholder="openid email profile"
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
                : 'Set the Base URL above to see the callback URL.'}
            </small>
          </div>
          <span class="badge secondary">OIDC</span>
        </div>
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
{:else}
  <div class="card admin-users-card">
    <span>Users</span>
    <h3>User management</h3>
    <p class="helper">Manage the admin account and linked identity providers.</p>

    {#if userMessage}
      <div class="notice">{userMessage}</div>
    {/if}

    <div class="admin-users-body">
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
                <div>
                  <strong>{user.name || user.email}</strong>
                  <small>{user.email}</small>
                </div>
                <button type="button" class="btn ghost" on:click={() => revokeSessions(user.id)}>
                  Revoke sessions
                </button>
              </div>
              <div class="user-meta">
                <span>Created: {formatDate(user.createdAt)}</span>
                <span>Updated: {formatDate(user.updatedAt)}</span>
                <span>{user.sessions?.length ?? 0} sessions</span>
              </div>
              <div class="account-grid">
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
  </div>
{/if}
