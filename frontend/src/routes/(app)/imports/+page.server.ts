export const load = async ({ fetch }) => {
  let imports = [];

  try {
    const response = await fetch('/relay/api/imports/history?limit=50');
    if (response.ok) {
      const payload = await response.json();
      imports = payload?.imports ?? [];
    }
  } catch {
    imports = [];
  }

  return { imports };
};
