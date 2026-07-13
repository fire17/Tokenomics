// useRoll — the ONE number tween (Pulse's vitals and the Levers simulator both roll
// their readouts; they carried byte-identical copies of this hook before). Tweens the
// displayed value toward `target` on an easeOutCubic over `ms`, and SNAPS under
// prefers-reduced-motion (the honesty of a number never depends on the animation).
import { useEffect, useRef, useState } from 'preact/hooks';

const reducedMotion = (): boolean =>
  typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches;

/** @param fromZero start the very first roll at 0 (the mount count-up Pulse's vitals
 *  use); default starts at `target`, so only later changes animate. */
export function useRoll(target: number, ms = 420, fromZero = false): number {
  const [val, setVal] = useState(fromZero ? 0 : target);
  const from = useRef(fromZero ? 0 : target);
  useEffect(() => {
    if (reducedMotion()) { setVal(target); from.current = target; return; }
    const a = from.current;
    const start = (typeof performance !== 'undefined' ? performance.now() : Date.now());
    let raf = 0;
    const tick = (now: number) => {
      const p = Math.min(1, (now - start) / ms);
      const e = 1 - Math.pow(1 - p, 3);
      setVal(a + (target - a) * e);
      if (p < 1) raf = requestAnimationFrame(tick);
      else from.current = target;
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [target]);
  return val;
}
