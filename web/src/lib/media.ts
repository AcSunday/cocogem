import { useSyncExternalStore } from "react";

/** Subscribes to a CSS media query; environments without matchMedia (jsdom)
 * report `false`, which keeps the desktop layout as the default. */
export function useMedia(query: string): boolean {
  return useSyncExternalStore(
    (notify) => {
      if (typeof window === "undefined" || typeof window.matchMedia !== "function")
        return () => {};
      const media = window.matchMedia(query);
      media.addEventListener?.("change", notify);
      return () => media.removeEventListener?.("change", notify);
    },
    () =>
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia(query).matches,
    () => false,
  );
}

/** The phone breakpoint shared by CSS (`max-width: 700px`) and layout code. */
export const PHONE_QUERY = "(max-width: 700px)";
