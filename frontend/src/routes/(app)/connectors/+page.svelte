<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { invalidateAll } from '$app/navigation';
  import { onMount } from 'svelte';

  export let data;

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';
  let availability = {
    newpipe: data?.availability?.newpipe !== false,
    invidious: data?.availability?.invidious !== false,
    tubeshelf: data?.availability?.tubeshelf !== false
  };

  let loading = false;
  let configSaving = false;
  let pullRunning = false;
  let pushRunning = false;

  let noticeStatus = 'idle';
  let noticeMessage = '';
  let pullResult = null;
  let pushResult = null;

  let connectorConfig = {
    newpipe: {
      enabled: Boolean(data?.userConnectors?.newpipe?.enabled)
    },
    invidious: {
      enabled: Boolean(data?.userConnectors?.invidious?.enabled),
      instance: data?.userConnectors?.invidious?.instance || ''
    },
    tubeshelf: {
      enabled: Boolean(data?.userConnectors?.tubeshelf?.enabled),
      endpoint: data?.userConnectors?.tubeshelf?.endpoint || ''
    }
  };

  let invidiousSync = {
    token: '',
    replace: false,
    prune: false
  };

  let activeConfig = null;

  $: configuredCount =
    Number(availability.newpipe && connectorConfig.newpipe.enabled) +
    Number(
      availability.invidious &&
        connectorConfig.invidious.enabled &&
        connectorConfig.invidious.instance.trim().length > 0
    ) +
    Number(
      availability.tubeshelf &&
        connectorConfig.tubeshelf.enabled &&
        connectorConfig.tubeshelf.endpoint.trim().length > 0
    );
  $: configurableCount =
    Number(availability.newpipe) + Number(availability.invidious) + Number(availability.tubeshelf);

  const setNotice = (status, message) => {
    noticeStatus = status;
    noticeMessage = message;
  };

  const applyUserConnectorPayload = (payload) => {
    const settings = payload?.settings ?? payload;
    availability = {
      newpipe:
        payload?.availability?.newpipe !== undefined
          ? Boolean(payload.availability.newpipe)
          : availability.newpipe,
      invidious:
        payload?.availability?.invidious !== undefined
          ? Boolean(payload.availability.invidious)
          : availability.invidious,
      tubeshelf:
        payload?.availability?.tubeshelf !== undefined
          ? Boolean(payload.availability.tubeshelf)
          : availability.tubeshelf
    };
    connectorConfig = {
      newpipe: {
        enabled: Boolean(settings?.newpipe?.enabled)
      },
      invidious: {
        enabled: Boolean(settings?.invidious?.enabled),
        instance: settings?.invidious?.instance || ''
      },
      tubeshelf: {
        enabled: Boolean(settings?.tubeshelf?.enabled),
        endpoint: settings?.tubeshelf?.endpoint || ''
      }
    };
  };

  const loadConnectorState = async () => {
    loading = true;
    try {
      const userConnectorsRes = await fetch('/api/user/connectors');

      if (userConnectorsRes.ok) {
        const payload = await userConnectorsRes.json();
        applyUserConnectorPayload(payload);
      }
    } catch (error) {
      setNotice('error', error?.message || 'Failed to load integrations.');
    } finally {
      loading = false;
    }
  };

  const saveConnectorConfig = async () => {
    configSaving = true;
    setNotice('idle', '');

    try {
      const res = await fetch('/api/user/connectors', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(connectorConfig)
      });
      const payload = await res.json();

      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to save integration settings.');
      }

      applyUserConnectorPayload(payload);

      setNotice('success', 'Integration settings saved.');
      await invalidateAll();
    } catch (error) {
      setNotice('error', error?.message || 'Failed to save integration settings.');
    } finally {
      configSaving = false;
    }
  };

  const runPull = async () => {
    if (!availability.invidious) {
      setNotice('error', 'Invidious integration is disabled by your administrator.');
      return;
    }
    if (!connectorConfig.invidious.enabled) {
      setNotice('error', 'Enable Invidious first.');
      return;
    }
    if (!connectorConfig.invidious.instance.trim()) {
      setNotice('error', 'Invidious instance is required.');
      return;
    }
    if (!invidiousSync.token.trim()) {
      setNotice('error', 'Invidious token is required.');
      return;
    }

    pullRunning = true;
    pushResult = null;
    setNotice('idle', '');

    try {
      const res = await fetch(`${apiBase}/api/connectors/invidious/pull`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          instance: connectorConfig.invidious.instance.trim(),
          token: invidiousSync.token.trim(),
          replace: invidiousSync.replace
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to pull from Invidious.');
      }
      pullResult = payload;
      setNotice(
        'success',
        `Pulled ${payload.remoteCount} subscriptions from Invidious. Canonical list now has ${payload.finalCount}.`
      );
      await loadConnectorState();
    } catch (error) {
      setNotice('error', error?.message || 'Failed to pull from Invidious.');
    } finally {
      pullRunning = false;
    }
  };

  const runPush = async () => {
    if (!availability.invidious) {
      setNotice('error', 'Invidious integration is disabled by your administrator.');
      return;
    }
    if (!connectorConfig.invidious.enabled) {
      setNotice('error', 'Enable Invidious first.');
      return;
    }
    if (!connectorConfig.invidious.instance.trim()) {
      setNotice('error', 'Invidious instance is required.');
      return;
    }
    if (!invidiousSync.token.trim()) {
      setNotice('error', 'Invidious token is required.');
      return;
    }

    pushRunning = true;
    pullResult = null;
    setNotice('idle', '');

    try {
      const res = await fetch(`${apiBase}/api/connectors/invidious/push`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          instance: connectorConfig.invidious.instance.trim(),
          token: invidiousSync.token.trim(),
          prune: invidiousSync.prune
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to push to Invidious.');
      }
      pushResult = payload;
      setNotice(
        'success',
        `Invidious sync complete: +${payload.added} added, -${payload.removed} removed, ${payload.failed} failed.`
      );
    } catch (error) {
      setNotice('error', error?.message || 'Failed to push to Invidious.');
    } finally {
      pushRunning = false;
    }
  };

  const toggleConfig = (key) => {
    activeConfig = activeConfig === key ? null : key;
  };

  onMount(loadConnectorState);
</script>

<div class="section-header">
  <div>
    <h1>Integrations</h1>
    <p>Configure your connectors and import bridges in one place.</p>
  </div>
  <div class="section-actions">
    <button type="button" class="btn ghost" on:click={loadConnectorState} disabled={loading || configSaving}>
      {loading ? 'Refreshing…' : 'Refresh'}
    </button>
    <button type="button" class="btn primary" on:click={saveConnectorConfig} disabled={configSaving || loading}>
      {configSaving ? 'Saving…' : 'Save configuration'}
    </button>
  </div>
</div>

{#if noticeMessage}
  <div class={`notice ${noticeStatus === 'success' ? 'notice--success' : ''}`}>{noticeMessage}</div>
{/if}

<div class="card">
  <span>Your setup</span>
  <h3>Application configurations</h3>
  <p class="helper">
    Configured {configuredCount} of {configurableCount} available integrations for your account.
    {#if configurableCount < 3}
      Some integrations are disabled globally by your administrator.
    {/if}
  </p>

  <div class="list">
    <div class="list-item">
      <div class="list-item__meta">
        <strong>NewPipe mobile import</strong>
        <small>
          {#if !availability.newpipe}
            Disabled by admin
          {:else if connectorConfig.newpipe.enabled}
            Configured
          {:else}
            Unconfigured
          {/if}
        </small>
      </div>
      <div class="section-actions">
        <span class={`badge ${!availability.newpipe ? '' : connectorConfig.newpipe.enabled ? 'success' : 'secondary'}`}>
          {!availability.newpipe ? 'Disabled' : connectorConfig.newpipe.enabled ? 'Configured' : 'Unconfigured'}
        </span>
        <button
          type="button"
          class="btn muted"
          on:click={() => toggleConfig('newpipe')}
          disabled={!availability.newpipe}
        >
          {activeConfig === 'newpipe' ? 'Close' : 'Configure'}
        </button>
      </div>
    </div>

    <div class="list-item">
      <div class="list-item__meta">
        <strong>Invidious API sync</strong>
        <small>
          {#if !availability.invidious}
            Disabled by admin
          {:else if connectorConfig.invidious.enabled && connectorConfig.invidious.instance}
            Configured for {connectorConfig.invidious.instance}
          {:else}
            Unconfigured
          {/if}
        </small>
      </div>
      <div class="section-actions">
        <span class={`badge ${!availability.invidious ? '' : connectorConfig.invidious.enabled && connectorConfig.invidious.instance ? 'success' : 'secondary'}`}>
          {!availability.invidious
            ? 'Disabled'
            : connectorConfig.invidious.enabled && connectorConfig.invidious.instance
              ? 'Configured'
              : 'Unconfigured'}
        </span>
        <button
          type="button"
          class="btn muted"
          on:click={() => toggleConfig('invidious')}
          disabled={!availability.invidious}
        >
          {activeConfig === 'invidious' ? 'Close' : 'Configure'}
        </button>
      </div>
    </div>

    <div class="list-item">
      <div class="list-item__meta">
        <strong>TubeShelf endpoint sync</strong>
        <small>
          {#if !availability.tubeshelf}
            Disabled by admin
          {:else if connectorConfig.tubeshelf.enabled && connectorConfig.tubeshelf.endpoint}
            Configured for {connectorConfig.tubeshelf.endpoint}
          {:else}
            Unconfigured
          {/if}
        </small>
      </div>
      <div class="section-actions">
        <span class={`badge ${!availability.tubeshelf ? '' : connectorConfig.tubeshelf.enabled && connectorConfig.tubeshelf.endpoint ? 'success' : 'secondary'}`}>
          {!availability.tubeshelf
            ? 'Disabled'
            : connectorConfig.tubeshelf.enabled && connectorConfig.tubeshelf.endpoint
              ? 'Configured'
              : 'Unconfigured'}
        </span>
        <button
          type="button"
          class="btn muted"
          on:click={() => toggleConfig('tubeshelf')}
          disabled={!availability.tubeshelf}
        >
          {activeConfig === 'tubeshelf' ? 'Close' : 'Configure'}
        </button>
      </div>
    </div>
  </div>
</div>

{#if activeConfig}
  <div class="card">
    <span>Integration settings</span>
    {#if activeConfig === 'newpipe'}
      <h3>NewPipe mobile import</h3>
      {#if !availability.newpipe}
        <div class="notice">This integration is disabled globally by an administrator.</div>
      {:else}
        <label class="toggle">
          <div>
            <strong>Enable NewPipe mobile uploads</strong>
            <small>Shows the Mobile upload entry in your profile menu.</small>
          </div>
          <input type="checkbox" bind:checked={connectorConfig.newpipe.enabled} />
        </label>
      {/if}
    {/if}

    {#if activeConfig === 'invidious'}
      <h3>Invidious API sync</h3>
      {#if !availability.invidious}
        <div class="notice">This integration is disabled globally by an administrator.</div>
      {:else}
        <div class="form-grid">
          <label class="toggle">
            <div>
              <strong>Enable Invidious sync</strong>
              <small>Allows pull/push operations for your account.</small>
            </div>
            <input type="checkbox" bind:checked={connectorConfig.invidious.enabled} />
          </label>
          <label class="field">
            Invidious instance URL
            <input
              type="url"
              bind:value={connectorConfig.invidious.instance}
              placeholder="https://invidious.example"
            />
            <small class="helper">Used for your pull/push requests.</small>
          </label>
          <label class="field">
            API token
            <input type="password" bind:value={invidiousSync.token} placeholder="Paste Invidious auth token" />
            <small class="helper">Not stored by SubRelay.</small>
          </label>
          <label class="toggle">
            <div>
              <strong>Replace canonical list on pull</strong>
              <small>If disabled, only missing channels are added.</small>
            </div>
            <input type="checkbox" bind:checked={invidiousSync.replace} />
          </label>
          <label class="toggle">
            <div>
              <strong>Prune remote on push</strong>
              <small>Remove channels from Invidious that are not in SubRelay.</small>
            </div>
            <input type="checkbox" bind:checked={invidiousSync.prune} />
          </label>
        </div>

        <div class="section-actions">
          <button
            type="button"
            class="btn primary"
            on:click={runPull}
            disabled={pullRunning || pushRunning || !connectorConfig.invidious.enabled || !availability.invidious}
          >
            {pullRunning ? 'Pulling…' : 'Pull from Invidious'}
          </button>
          <button
            type="button"
            class="btn ghost"
            on:click={runPush}
            disabled={pushRunning || pullRunning || !connectorConfig.invidious.enabled || !availability.invidious}
          >
            {pushRunning ? 'Pushing…' : 'Push to Invidious'}
          </button>
        </div>
      {/if}
    {/if}

    {#if activeConfig === 'tubeshelf'}
      <h3>TubeShelf endpoint sync</h3>
      {#if !availability.tubeshelf}
        <div class="notice">This integration is disabled globally by an administrator.</div>
      {:else}
        <div class="form-grid">
          <label class="toggle">
            <div>
              <strong>Enable TubeShelf sync</strong>
              <small>Allows future pull/push operations for your account.</small>
            </div>
            <input type="checkbox" bind:checked={connectorConfig.tubeshelf.enabled} />
          </label>
          <label class="field">
            TubeShelf endpoint URL
            <input
              type="url"
              bind:value={connectorConfig.tubeshelf.endpoint}
              placeholder="https://tubeshelf.example/api"
            />
            <small class="helper">Stored per user to support personal TubeShelf instances.</small>
          </label>
        </div>
      {/if}
    {/if}
  </div>
{/if}

{#if pullResult}
  <div class="card">
    <span>Invidious pull result</span>
    <h3>Diff summary</h3>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Changes</strong>
          <small>
            +{pullResult?.diff?.summary?.added ?? 0}
            · ~{pullResult?.diff?.summary?.updated ?? 0}
            · -{pullResult?.diff?.summary?.removed ?? 0}
            · ={pullResult?.diff?.summary?.unchanged ?? 0}
          </small>
        </div>
        <span class="badge success">Imported</span>
      </div>
    </div>
    {#if pullResult?.warnings?.length}
      <div class="helper">Warnings: {pullResult.warnings.join(' · ')}</div>
    {/if}
  </div>
{/if}

{#if pushResult}
  <div class="card">
    <span>Invidious push result</span>
    <h3>Sync summary</h3>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Changes</strong>
          <small>
            +{pushResult?.added ?? 0}
            · -{pushResult?.removed ?? 0}
            · failures {pushResult?.failed ?? 0}
          </small>
        </div>
        <span class="badge success">Synced</span>
      </div>
    </div>
    {#if pushResult?.warnings?.length}
      <div class="helper">Warnings: {pushResult.warnings.join(' · ')}</div>
    {/if}
  </div>
{/if}
