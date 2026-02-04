<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { onMount } from 'svelte';

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || 'http://localhost:8080';

  let subscriptions = [];
  let loading = true;
  let message = '';
  let error = '';
  let search = '';

  let newChannel = '';
  let newTitle = '';
  let adding = false;

  let editId = null;
  let editTitle = '';
  let editChannel = '';
  let saving = false;

  const loadSubscriptions = async () => {
    loading = true;
    error = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions`);
      if (!res.ok) {
        throw new Error(`Load failed with ${res.status}`);
      }
      const payload = await res.json();
      subscriptions = payload?.subscriptions ?? [];
    } catch (err) {
      error = err?.message || 'Failed to load subscriptions.';
    } finally {
      loading = false;
    }
  };

  const normalizeChannelInput = (value) => {
    const trimmed = value.trim();
    if (!trimmed) return '';
    if (!trimmed.includes('http')) return trimmed;

    try {
      const parsed = new URL(trimmed);
      const parts = parsed.pathname.split('/').filter(Boolean);
      if (parts[0] === 'channel' && parts[1]) return parts[1];
      if (parts[0] === '@' && parts[1]) return `@${parts[1]}`;
      if (parts[0]?.startsWith('@')) return parts[0];
      if (parts[0] === 'user' && parts[1]) return parts[1];
      if (parts[0] === 'c' && parts[1]) return parts[1];
      return trimmed;
    } catch {
      return trimmed;
    }
  };

  const addSubscription = async () => {
    const channelId = normalizeChannelInput(newChannel);
    if (!channelId) {
      error = 'Channel ID or URL is required.';
      return;
    }

    adding = true;
    error = '';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          channelId,
          title: newTitle.trim() || channelId,
          source: 'manual'
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to add subscription.');
      }
      subscriptions = [...subscriptions, payload.subscription];
      newChannel = '';
      newTitle = '';
      message = 'Subscription added.';
    } catch (err) {
      error = err?.message || 'Failed to add subscription.';
    } finally {
      adding = false;
    }
  };

  const startEdit = (item) => {
    editId = item.id;
    editTitle = item.title;
    editChannel = item.channelId;
  };

  const cancelEdit = () => {
    editId = null;
    editTitle = '';
    editChannel = '';
  };

  const saveEdit = async () => {
    if (!editId) return;
    const channelId = normalizeChannelInput(editChannel);
    if (!channelId) {
      error = 'Channel ID or URL is required.';
      return;
    }

    saving = true;
    error = '';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/${editId}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          channelId,
          title: editTitle.trim()
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update subscription.');
      }
      await loadSubscriptions();
      cancelEdit();
      message = 'Subscription updated.';
    } catch (err) {
      error = err?.message || 'Failed to update subscription.';
    } finally {
      saving = false;
    }
  };

  const removeSubscription = async (item) => {
    if (!confirm(`Remove ${item.title}?`)) return;
    error = '';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/${item.id}`, {
        method: 'DELETE'
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to remove subscription.');
      }
      subscriptions = subscriptions.filter((sub) => sub.id !== item.id);
      message = 'Subscription removed.';
    } catch (err) {
      error = err?.message || 'Failed to remove subscription.';
    }
  };

  $: filtered = subscriptions.filter((sub) => {
    const query = search.trim().toLowerCase();
    if (!query) return true;
    return (
      sub.title?.toLowerCase().includes(query) ||
      sub.channelId?.toLowerCase().includes(query) ||
      sub.source?.toLowerCase().includes(query)
    );
  });

  onMount(loadSubscriptions);
</script>

<div class="section-header">
  <div>
    <h1>Subscriptions</h1>
    <p>This list is the canonical source of truth for every downstream sync.</p>
  </div>
  <div class="section-actions">
    <button type="button" class="btn ghost" on:click={loadSubscriptions} disabled={loading}>
      Refresh
    </button>
  </div>
</div>

{#if message}
  <div class="notice notice--success">{message}</div>
{/if}
{#if error}
  <div class="notice">{error}</div>
{/if}

<div class="grid-2">
  <div class="card">
    <span>Add channel</span>
    <h3>New subscription</h3>
    <div class="form-grid">
      <label class="field">
        Channel URL or ID
        <input
          type="text"
          placeholder="https://www.youtube.com/channel/..."
          bind:value={newChannel}
        />
      </label>
      <label class="field">
        Display name
        <input type="text" placeholder="Optional title" bind:value={newTitle} />
      </label>
    </div>
    <button type="button" class="btn primary" on:click={addSubscription} disabled={adding}>
      {adding ? 'Adding…' : 'Add subscription'}
    </button>
  </div>
  <div class="card">
    <span>Search</span>
    <h3>Filter your list</h3>
    <label class="field">
      Search
      <input type="text" placeholder="Search title, channel, or source" bind:value={search} />
    </label>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>{filtered.length}</strong>
          <small>subscriptions shown</small>
        </div>
        <span class="badge secondary">Live</span>
      </div>
    </div>
  </div>
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Library</h2>
      <p>Edit, update, or remove channels in your canonical list.</p>
    </div>
  </div>

  {#if loading}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Loading subscriptions…</strong>
          <small>Pulling the current source of truth.</small>
        </div>
      </div>
    </div>
  {:else if filtered.length === 0}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No subscriptions yet.</strong>
          <small>Add your first channel to start syncing.</small>
        </div>
      </div>
    </div>
  {:else}
    <div class="subscription-grid">
      {#each filtered as sub}
        <div class="subscription-card">
          {#if editId === sub.id}
            <div class="form-grid">
              <label class="field">
                Title
                <input type="text" bind:value={editTitle} />
              </label>
              <label class="field">
                Channel ID / URL
                <input type="text" bind:value={editChannel} />
              </label>
            </div>
            <div class="subscription-actions">
              <button type="button" class="btn primary" on:click={saveEdit} disabled={saving}>
                {saving ? 'Saving…' : 'Save'}
              </button>
              <button type="button" class="btn ghost" on:click={cancelEdit} disabled={saving}>
                Cancel
              </button>
            </div>
          {:else}
            <div class="subscription-meta">
              <strong>{sub.title}</strong>
              <small>{sub.channelId}</small>
              <small>Source: {sub.source || 'manual'}</small>
            </div>
            <div class="subscription-actions">
              <button type="button" class="btn ghost" on:click={() => startEdit(sub)}>
                Edit
              </button>
              <button type="button" class="btn muted" on:click={() => removeSubscription(sub)}>
                Remove
              </button>
            </div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>
