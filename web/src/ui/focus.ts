const FOCUSABLE = [
  "a[href]",
  "button:not([disabled])",
  "input:not([disabled]):not([type='hidden'])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "summary",
  "[tabindex]:not([tabindex='-1'])",
].join(",");

// The browser can tell whether an element is drawn. A test environment
// without layout cannot, and there every element counts as drawn.
function isDrawn(element: HTMLElement): boolean {
  return (
    typeof element.checkVisibility !== "function" ||
    element.checkVisibility({ visibilityProperty: true })
  );
}

// Tab stops once at a group of radio buttons: at the chosen one, or at the
// first one when none is chosen. The arrow keys move inside the group.
function isTabStopOfItsGroup(element: HTMLElement, candidates: readonly HTMLElement[]): boolean {
  if (!(element instanceof HTMLInputElement) || element.type !== "radio" || element.name === "") {
    return true;
  }
  const group = candidates.filter(
    (other): other is HTMLInputElement =>
      other instanceof HTMLInputElement &&
      other.type === "radio" &&
      other.name === element.name &&
      other.form === element.form,
  );
  return element === (group.find((radio) => radio.checked) ?? group[0]);
}

/**
 * Returns the elements inside root that the Tab key can reach, in document
 * order. An element does not count when it is inside a hidden or inert part,
 * when it is not drawn, or when it is a radio button that Tab passes over.
 */
export function focusableWithin(root: HTMLElement): HTMLElement[] {
  const candidates = Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (element) =>
      element.tabIndex >= 0 && !element.closest("[hidden], [inert]") && isDrawn(element),
  );
  return candidates.filter((element) => isTabStopOfItsGroup(element, candidates));
}
