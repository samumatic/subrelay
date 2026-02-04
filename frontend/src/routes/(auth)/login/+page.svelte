<script>
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';
  import { page } from '$app/stores';

  let email = '';
  let password = '';
  let rememberMe = true;
  let error = '';
  let loading = false;

  $: redirectTo = $page.url.searchParams.get('redirect') || '/';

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
</script>

<div>
  <span class="badge secondary">Better Auth</span>
  <h1 style="margin-top: 12px;">Welcome back</h1>
  <p class="helper" style="margin-top: 8px;">
    Sign in to manage your sync connectors and relay policies.
  </p>
</div>

{#if error}
  <div class="notice">{error}</div>
{/if}

<div class="field">
  <label for="email">Email</label>
  <input id="email" type="email" bind:value={email} placeholder="you@example.com" autocomplete="email" />
</div>

<div class="field">
  <label for="password">Password</label>
  <input
    id="password"
    type="password"
    bind:value={password}
    placeholder="••••••••"
    autocomplete="current-password"
  />
</div>

<label class="field" style="flex-direction: row; align-items: center; gap: 10px;">
  <input type="checkbox" bind:checked={rememberMe} />
  Keep me signed in
</label>

<button type="button" class="btn primary" on:click={handleSignIn} disabled={loading}>
  {loading ? 'Signing in...' : 'Sign in'}
</button>

<p class="helper">
  Only the admin account can access this relay instance.
</p>
