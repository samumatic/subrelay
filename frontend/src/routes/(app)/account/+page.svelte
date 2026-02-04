<script>
  import { authClient } from '$lib/auth-client';

  const session = authClient.useSession();
  $: user = $session?.data?.user ?? null;

  let status = 'idle';
  let message = '';
  let form = {
    currentPassword: '',
    newPassword: '',
    confirmPassword: ''
  };

  const changePassword = async () => {
    message = '';
    status = 'idle';

    if (!form.currentPassword || !form.newPassword || !form.confirmPassword) {
      status = 'error';
      message = 'Please fill in all fields.';
      return;
    }

    if (form.newPassword !== form.confirmPassword) {
      status = 'error';
      message = 'New password and confirmation do not match.';
      return;
    }

    status = 'saving';
    try {
      const res = await fetch('/api/user/password', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          currentPassword: form.currentPassword,
          newPassword: form.newPassword
        })
      });

      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update password.');
      }

      status = 'success';
      message = 'Password updated. Other sessions were revoked.';
      form = {
        currentPassword: '',
        newPassword: '',
        confirmPassword: ''
      };
    } catch (error) {
      status = 'error';
      message = error?.message || 'Failed to update password.';
    }
  };
</script>

<div class="section-header">
  <div>
    <h1>Account Security</h1>
    <p>Manage your sign-in credentials.</p>
  </div>
</div>

<div class="card">
  <span>Password</span>
  <h3>Change your password</h3>
  <p class="helper">Signed in as {user?.email || 'user'}.</p>
  <p class="helper">Use 12+ characters with upper/lowercase letters, numbers, and symbols.</p>

  {#if message}
    <div class={`notice ${status === 'success' ? 'notice--success' : ''}`}>{message}</div>
  {/if}

  <div class="user-create-grid">
    <label class="field">
      Current password
      <input type="password" bind:value={form.currentPassword} autocomplete="current-password" />
    </label>
    <label class="field">
      New password
      <input type="password" bind:value={form.newPassword} autocomplete="new-password" />
    </label>
    <label class="field">
      Confirm new password
      <input type="password" bind:value={form.confirmPassword} autocomplete="new-password" />
    </label>
  </div>

  <button type="button" class="btn primary" on:click={changePassword} disabled={status === 'saving'}>
    {status === 'saving' ? 'Updating…' : 'Change password'}
  </button>
</div>
