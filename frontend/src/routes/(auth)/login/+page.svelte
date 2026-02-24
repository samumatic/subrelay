<script>
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';
  import { page } from '$app/stores';
  import { normalizeAppRedirect } from '$lib/safe-redirect';
  import {
    getFailedPasswordPolicyRules,
    isPasswordPolicyError,
    validatePasswordStrength
  } from '$lib/password-policy';

  export let data;

  let email = '';
  let password = '';
  let rememberMe = true;
  let registerName = '';
  let registerEmail = '';
  let registerPassword = '';
  let registerConfirmPassword = '';
  let mode = 'signin';
  let error = '';
  let loading = false;
  let oauthLoading = false;
  let registerLoading = false;
  let showRegisterPasswordPolicy = false;

  $: redirectTo = normalizeAppRedirect($page.url.searchParams.get('redirect'), {
    origin: $page.url.origin
  });
  $: oidc = data?.oidc;
  $: registrationEnabled = Boolean(data?.registrationEnabled);
  $: emailPasswordDisabled = Boolean(data?.emailPasswordLoginDisabled);
  $: registerPasswordRules = showRegisterPasswordPolicy
    ? getFailedPasswordPolicyRules(registerPassword)
    : [];

  const handleSignIn = async () => {
    error = '';
    if (emailPasswordDisabled) {
      error = 'Email/password login is disabled. Use OIDC sign-in.';
      return;
    }
    loading = true;

    const { error: signInError } = await authClient.signIn.email(
      {
        email,
        password,
        rememberMe,
        callbackURL: redirectTo
      },
      {
        onSuccess: () => {
          goto(redirectTo);
        },
        onError: (ctx) => {
          error = ctx.error?.message || 'Sign in failed.';
        }
      }
    );

    if (signInError) {
      error = signInError.message || 'Sign in failed.';
    }

    loading = false;
  };

  const handleSignUp = async () => {
    error = '';
    if (emailPasswordDisabled) {
      error = 'Email/password login is disabled. Use OIDC sign-in.';
      return;
    }
    const trimmedName = registerName.trim();
    const trimmedEmail = registerEmail.trim().toLowerCase();

    if (!registrationEnabled) {
      error = 'User registration is disabled.';
      return;
    }
    if (!trimmedName || !trimmedEmail || !registerPassword || !registerConfirmPassword) {
      error = 'Please fill in all sign-up fields.';
      return;
    }
    const passwordError = validatePasswordStrength(registerPassword);
    if (passwordError) {
      error = passwordError;
      showRegisterPasswordPolicy = true;
      return;
    }
    showRegisterPasswordPolicy = false;
    if (registerPassword !== registerConfirmPassword) {
      error = 'Passwords do not match.';
      return;
    }

    registerLoading = true;

    const { error: signUpError } = await authClient.signUp.email(
      {
        name: trimmedName,
        email: trimmedEmail,
        password: registerPassword,
        callbackURL: redirectTo
      },
      {
        onSuccess: () => {
          goto(redirectTo);
        },
        onError: (ctx) => {
          error = ctx.error?.message || 'Sign up failed.';
        }
      }
    );

    if (signUpError) {
      error = signUpError.message || 'Sign up failed.';
      if (isPasswordPolicyError(error)) {
        showRegisterPasswordPolicy = true;
      }
    }

    if (!signUpError) {
      registerName = '';
      registerEmail = '';
      registerPassword = '';
      registerConfirmPassword = '';
      showRegisterPasswordPolicy = false;
    }

    registerLoading = false;
  };

  const handleOidcSignIn = async () => {
    if (!oidc?.enabled) return;
    error = '';
    oauthLoading = true;

    const { error: oauthError } = await authClient.signIn.oauth2(
      {
        providerId: oidc.providerId,
        callbackURL: redirectTo,
        scopes: oidc.scopes?.length ? oidc.scopes : undefined
      },
      {
        onError: (ctx) => {
          error = ctx.error?.message || 'OIDC sign in failed.';
        }
      }
    );

    if (oauthError) {
      error = oauthError.message || 'OIDC sign in failed.';
      oauthLoading = false;
    }
  };
</script>

<div>
  <h1>
    {#if emailPasswordDisabled}
      Continue with single sign-on
    {:else}
      {mode === 'signin' ? 'Welcome back' : 'Create your account'}
    {/if}
  </h1>
  <p class="helper" style="margin-top: 8px;">
    {#if emailPasswordDisabled}
      Email/password login is disabled for this relay.
    {:else}
      {mode === 'signin'
        ? 'Sign in to manage your sync connectors and relay policies.'
        : 'Create an account to start syncing with SubRelay.'}
    {/if}
  </p>
</div>

{#if error}
  <div class="notice">{error}</div>
{/if}

{#if registrationEnabled && !emailPasswordDisabled}
  <div class="auth-mode-switch" role="tablist" aria-label="Auth mode">
    <button
      type="button"
      role="tab"
      class={`auth-mode-btn ${mode === 'signin' ? 'active' : ''}`}
      aria-selected={mode === 'signin'}
      on:click={() => {
        mode = 'signin';
        error = '';
        showRegisterPasswordPolicy = false;
      }}
    >
      Sign in
    </button>
    <button
      type="button"
      role="tab"
      class={`auth-mode-btn ${mode === 'signup' ? 'active' : ''}`}
      aria-selected={mode === 'signup'}
      on:click={() => {
        mode = 'signup';
        error = '';
      }}
    >
      Register
    </button>
  </div>
{/if}

{#if !emailPasswordDisabled && mode === 'signin'}
  <form class="form-grid" on:submit|preventDefault={handleSignIn} autocomplete="on">
    <div class="field">
      <label for="email">Email</label>
      <input id="email" name="username" type="email" bind:value={email} placeholder="you@example.com" autocomplete="username" />
    </div>

    <div class="field">
      <label for="password">Password</label>
      <input id="password" name="current-password" type="password" bind:value={password} autocomplete="current-password" />
    </div>

    <label class="auth-checkbox-row">
      <input type="checkbox" bind:checked={rememberMe} />
      <span>Keep me signed in</span>
    </label>

    <button type="submit" class="btn primary" disabled={loading}>
      {loading ? 'Signing in...' : 'Sign in'}
    </button>

  {#if oidc?.enabled}
    <div class="auth-divider">
      <span>or</span>
    </div>
    <button type="button" class="btn ghost" on:click={handleOidcSignIn} disabled={oauthLoading}>
      {oauthLoading ? 'Connecting…' : `Sign in with ${oidc.providerName}`}
    </button>
  {/if}
  </form>
{:else if !emailPasswordDisabled && registrationEnabled}
  <form class="form-grid" on:submit|preventDefault={handleSignUp} autocomplete="on">
    <div class="field">
      <label for="register-name">Name</label>
      <input id="register-name" name="name" type="text" bind:value={registerName} autocomplete="name" />
    </div>

    <div class="field">
      <label for="register-email">Email</label>
      <input
        id="register-email"
        name="username"
        type="email"
        bind:value={registerEmail}
        placeholder="you@example.com"
        autocomplete="username"
      />
    </div>

    <div class="field">
      <label for="register-password">Password</label>
      <input
        id="register-password"
        name="new-password"
        type="password"
        bind:value={registerPassword}
        autocomplete="new-password"
        aria-describedby={registerPasswordRules.length ? 'register-password-policy' : undefined}
      />
    </div>
    {#if registerPasswordRules.length}
      <ul id="register-password-policy" class="password-policy password-policy--issues">
        {#each registerPasswordRules as rule}
          <li>{rule.label}</li>
        {/each}
      </ul>
    {/if}

    <div class="field">
      <label for="register-password-confirm">Confirm password</label>
      <input
        id="register-password-confirm"
        name="new-password-confirm"
        type="password"
        bind:value={registerConfirmPassword}
        autocomplete="new-password"
      />
    </div>

    <button type="submit" class="btn primary" disabled={registerLoading}>
      {registerLoading ? 'Creating account...' : 'Create account'}
    </button>
  </form>
{:else}
  <div class="form-grid">
    {#if oidc?.enabled}
      <button type="button" class="btn primary" on:click={handleOidcSignIn} disabled={oauthLoading}>
        {oauthLoading ? 'Connecting…' : `Sign in with ${oidc.providerName}`}
      </button>
    {:else}
      <div class="notice">
        Email/password login is disabled and no OIDC provider is configured yet. Contact an administrator.
      </div>
    {/if}
  </div>
{/if}
