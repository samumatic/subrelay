import { svelteKitHandler } from 'better-auth/svelte-kit';
import { building } from '$app/environment';
import { auth } from '$lib/auth';
import { ensureUserManagementSchema, isUserDisabled } from '$lib/user-management.server';

export async function handle({ event, resolve }) {
  await ensureUserManagementSchema();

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
