import { svelteKitHandler } from 'better-auth/svelte-kit';
import { building } from '$app/environment';
import { getAuth, isEmailPasswordLoginDisabled } from '$lib/auth';
import { ensureUserManagementSchema, isUserDisabled } from '$lib/user-management.server';
import { validatePasswordStrength } from '$lib/password-policy';
import { ensureUserConnectorSchema } from '$lib/user-connectors.server';

async function extractPasswordField(request: Request, field: string) {
  const contentType = request.headers.get('content-type') || '';
  const clonedRequest = request.clone();

  if (contentType.includes('application/json')) {
    const body = (await clonedRequest.json().catch(() => null)) as Record<string, unknown> | null;
    const value = body?.[field];
    return typeof value === 'string' ? value : null;
  }

  if (
    contentType.includes('application/x-www-form-urlencoded') ||
    contentType.includes('multipart/form-data')
  ) {
    const form = await clonedRequest.formData().catch(() => null);
    const password = form?.get(field);
    return typeof password === 'string' ? password : null;
  }

  return null;
}

const newPasswordPaths = [
  '/api/auth/change-password',
  '/api/auth/set-password',
  '/api/auth/reset-password'
];

export async function handle({ event, resolve }) {
  await ensureUserManagementSchema();
  await ensureUserConnectorSchema();

  const isEmailSignupPath = event.url.pathname.startsWith('/api/auth/sign-up/email');
  const emailPasswordDisabled = await isEmailPasswordLoginDisabled();
  if (
    emailPasswordDisabled &&
    (event.url.pathname.startsWith('/api/auth/sign-in/email') ||
      isEmailSignupPath)
  ) {
    return new Response(
      JSON.stringify({
        error: 'Email/password authentication is disabled. Use OIDC sign-in.'
      }),
      {
        status: 403,
        headers: { 'Content-Type': 'application/json' }
      }
    );
  }

  if (isEmailSignupPath) {
    const password = await extractPasswordField(event.request, 'password');
    const passwordError = password ? validatePasswordStrength(password) : 'Password is required.';
    if (passwordError) {
      return new Response(JSON.stringify({ error: passwordError }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' }
      });
    }
  }

  if (event.request.method === 'POST' && newPasswordPaths.includes(event.url.pathname.replace(/\/+$/, ''))) {
    const newPassword = await extractPasswordField(event.request, 'newPassword');
    const passwordError = newPassword ? validatePasswordStrength(newPassword) : 'Password is required.';
    if (passwordError) {
      return new Response(JSON.stringify({ error: passwordError }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' }
      });
    }
  }

  const auth = await getAuth();
  const session = await auth.api.getSession({
    headers: event.request.headers
  });

  const userId = session?.user?.id;
  const disabled = await isUserDisabled(userId);

  if (disabled && session?.session?.id) {
    // Hard-stop disabled users by invalidating their active server session.
    await auth.api.revokeSession({
      body: {
        token: session.session.token
      },
      headers: event.request.headers
    }).catch(() => undefined);
  }

  event.locals.session = disabled ? null : session;
  event.locals.user = disabled ? null : session?.user ?? null;

  return svelteKitHandler({ event, resolve, auth, building });
}
