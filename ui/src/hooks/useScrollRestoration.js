import { useEffect, useRef } from "react";
import { useHistory, useLocation } from "react-router-dom";

// Scroll position per history entry. Kept outside the page, so that it lasts
// when another page is visited; history keys are unique for the session
// (the first page loaded has none, which a Map also accepts).
const positions = new Map();

// For pages that scroll as a whole: back and forward return each history
// entry to where it was scrolled, and a new entry scrolls to `target` if given.
// ready: the page shows what the address names.
export default function useScrollRestoration({ enabled, ready, target }) {
  const history = useHistory();
  const key = useLocation().key;
  const handled = useRef(null);

  // Save the position of the entry being left; history listeners run before
  // the next entry is rendered
  useEffect(() => {
    if (!enabled) {
      return;
    }
    const previous = window.history.scrollRestoration;
    window.history.scrollRestoration = "manual";
    let leaving = history.location.key;
    const unlisten = history.listen((next) => {
      positions.set(leaving, window.scrollY);
      leaving = next.key;
    });
    return () => {
      unlisten();
      window.history.scrollRestoration = previous;
    };
  }, [enabled, history]);

  // Once per entry, so that rotating the screen doesn't scroll again
  useEffect(() => {
    if (!enabled || !ready || handled.current === key) {
      return;
    }
    handled.current = key;
    if (positions.has(key)) {
      window.scrollTo(0, positions.get(key));
    } else if (target) {
      window.scrollTo(0, target.getBoundingClientRect().top + window.scrollY);
    }
  }, [enabled, ready, key, target]);
}
