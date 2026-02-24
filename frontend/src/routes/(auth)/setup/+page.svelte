<script>
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';
  import { normalizeAppRedirect } from '$lib/safe-redirect';
  import {
    getFailedPasswordPolicyRules,
    isPasswordPolicyError,
    validatePasswordStrength
  } from '$lib/password-policy';

  export let data;

  let name = '';
  let email = '';
  let password = '';
  let confirmPassword = '';
  let error = '';
  let loading = false;
  let showSetupPasswordPolicy = false;

  const redirectTo = normalizeAppRedirect(data?.redirectTo, {
    origin: typeof window !== 'undefined' ? window.location.origin : undefined
  });
  $: setupPasswordRules = showSetupPasswordPolicy ? getFailedPasswordPolicyRules(password) : [];

  const handleSetup = async () => {
    error = '';

    if (!name || !email || !password) {
      error = 'Please fill in all fields.';
      return;
    }

    const passwordError = validatePasswordStrength(password);
    if (passwordError) {
      error = passwordError;
      showSetupPasswordPolicy = true;
      return;
    }
    showSetupPasswordPolicy = false;

    if (password !== confirmPassword) {
      error = 'Passwords do not match.';
      return;
    }

    loading = true;

    const { error: signUpError } = await authClient.signUp.email(
      {
        name,
        email,
        password,
        callbackURL: redirectTo
      },
      {
        onSuccess: () => {
          goto(redirectTo);
        },
        onError: (ctx) => {
          error = ctx.error?.message || 'Admin setup failed.';
        }
      }
    );

    if (signUpError) {
      error = signUpError.message || 'Admin setup failed.';
      if (isPasswordPolicyError(error)) {
        showSetupPasswordPolicy = true;
      }
    }

    loading = false;
  };
</script>

<div class="setup-overlay">
  <div class="setup-card">
    <div>
      <span class="badge secondary">First-time setup</span>
      <h1 style="margin-top: 12px;">Create the SubRelay admin</h1>
      <p class="helper" style="margin-top: 8px;">
        This account will own the relay configuration. Additional sign-ups are disabled.
      </p>
    </div>

    {#if error}
      <div class="notice">{error}</div>
    {/if}

    <form class="form-grid" autocomplete="on" on:submit|preventDefault={handleSetup}>
      <div class="field">
        <label for="name">Admin name</label>
        <input id="name" name="name" type="text" bind:value={name} placeholder="Relay operator" autocomplete="name" />
      </div>

      <div class="field">
        <label for="email">Admin email</label>
        <input
          id="email"
          name="username"
          type="email"
          bind:value={email}
          placeholder="you@example.com"
          autocomplete="username"
          autocapitalize="none"
          spellcheck="false"
        />
      </div>

      <div class="field">
        <label for="password">Password</label>
        <input
          id="password"
          name="new-password"
          type="password"
          bind:value={password}
          autocomplete="new-password"
          aria-describedby={setupPasswordRules.length ? 'setup-password-policy' : undefined}
        />
      </div>
      {#if setupPasswordRules.length}
        <ul id="setup-password-policy" class="password-policy password-policy--issues">
          {#each setupPasswordRules as rule}
            <li>{rule.label}</li>
          {/each}
        </ul>
      {/if}

      <div class="field">
        <label for="confirm">Confirm password</label>
        <input
          id="confirm"
          name="new-password-confirm"
          type="password"
          bind:value={confirmPassword}
          autocomplete="new-password"
        />
      </div>

      <button type="submit" class="btn primary" disabled={loading}>
        {loading ? 'Creating admin...' : 'Create admin account'}
      </button>
    </form>

    <p class="helper">
      You can change auth providers later, but the admin account remains unique.
    </p>
  </div>
</div>
