<script>
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';
  import { page } from '$app/stores';

  export let data;

  let email = '';
  let password = '';
  let rememberMe = true;
  let error = '';
  let loading = false;
  let oauthLoading = false;

  $: redirectTo = $page.url.searchParams.get('redirect') || '/';
  $: oidc = data?.oidc;

  const handleSignIn = async () => {
    error = '';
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
  <h1>Welcome back</h1>
  <p class="helper" style="margin-top: 8px;">
    Sign in to manage your sync connectors and relay policies.
  </p>
</div>

{#if error}
  <div class="notice">{error}</div>
{/if}

<form class="form-grid" on:submit|preventDefault={handleSignIn}>
  <div class="field">
    <label for="email">Email</label>
    <input id="email" type="email" bind:value={email} placeholder="you@example.com" autocomplete="email" />
  </div>

  <div class="field">
    <label for="password">Password</label>
    <input id="password" type="password" bind:value={password} autocomplete="current-password" />
  </div>

  <label class="field" style="flex-direction: row; align-items: center; gap: 10px;">
    <input type="checkbox" bind:checked={rememberMe} />
    Keep me signed in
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
