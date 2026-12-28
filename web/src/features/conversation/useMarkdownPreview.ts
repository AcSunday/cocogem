import { useEffect, useEffectEvent, useState } from "react";

// Rendering GFM on every token can occupy an entire frame on long replies.
// Sample only the visual preview. A finished message bypasses this delay and
// the authoritative stream always advances at its original rate.
export function useMarkdownPreview(text: string, streaming: boolean) {
  const sample = streaming && text.length > 4096;
  const [preview, setPreview] = useState(() => (sample ? text : ""));
  const publish = useEffectEvent(() => setPreview(text));
  const pending = sample && preview !== text;
  useEffect(() => {
    if (!pending) return;
    // A new token can arrive between sampling and React committing that
    // sample. Keep ticking until the committed preview actually catches up.
    const timer = setInterval(publish, 120);
    return () => clearInterval(timer);
  }, [pending]);
  return sample && preview && text.startsWith(preview) ? preview : text;
}
