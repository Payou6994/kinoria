/** Text types an <input> can be typed into (the others are boxes, buttons, sliders…). */
const NOT_TYPED = new Set(["checkbox", "radio", "button", "submit", "reset", "range", "color", "file", "image"]);

/** Tells whether Backspace erases in this element, instead of going back a page as on a remote. */
export function erasesText(el: { tagName: string; type?: string; readOnly?: boolean; disabled?: boolean }): boolean {
  return el.tagName === "INPUT" && !el.readOnly && !el.disabled && !NOT_TYPED.has(el.type ?? "");
}
