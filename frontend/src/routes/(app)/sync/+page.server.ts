export const load = async ({ fetch }) => {
  let res: Response | null = null;
  try {
    res = await fetch('/relay/api/sync/preview');
  } catch {
    res = null;
  }
  const preview = res?.ok ? await res.json() : { additions: 0, updates: 0, removals: 0 };

  return { preview };
};
