import { readable } from 'svelte/store';

/** Current time, ticking once per second (drives the uptime counters). */
export const now = readable(Date.now(), (set) => {
  const id = setInterval(() => set(Date.now()), 1000);
  return () => clearInterval(id);
});
