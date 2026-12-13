import type { Action } from 'svelte/action';
import { tick } from 'svelte';

// A field the focus scan accepts: enabled, editable and on screen. Buttons
// never qualify here: several dialogs are confirmations whose primary button
// deletes data, and Enter must not trigger it by default.
function isSelectableField(
  element: Element,
): element is HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement {
  if (element instanceof HTMLInputElement) {
    return (
      element.type !== 'hidden' &&
      element.type !== 'checkbox' &&
      element.type !== 'radio' &&
      !element.disabled &&
      !element.readOnly &&
      element.getClientRects().length > 0
    );
  }
  if (element instanceof HTMLTextAreaElement) {
    return !element.disabled && !element.readOnly && element.getClientRects().length > 0;
  }
  if (element instanceof HTMLSelectElement) {
    return !element.disabled && element.getClientRects().length > 0;
  }
  return false;
}

// An element marked data-autofocus is accepted when the browser will not
// refuse focus(): it is enabled and on screen. A tabindex alone makes any
// element programmatically focusable, so marked containers qualify too.
function isMarkedFocusable(element: Element): element is HTMLElement {
  if (element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement) {
    if (element.disabled || element.readOnly) {
      return false;
    }
  } else if (element instanceof HTMLSelectElement || element instanceof HTMLButtonElement) {
    if (element.disabled) {
      return false;
    }
  } else if (!element.hasAttribute('tabindex')) {
    return false;
  }
  return element.getClientRects().length > 0;
}

function focusTarget(node: HTMLElement): void {
  // A component may have focused something itself; never override that.
  const active = document.activeElement;
  if (active instanceof Node && node.contains(active)) {
    return;
  }

  const marked = node.querySelectorAll('[data-autofocus]');
  for (const candidate of marked) {
    if (isMarkedFocusable(candidate)) {
      candidate.focus();
      return;
    }
  }

  const fields = node.querySelectorAll('input, textarea, select');
  for (const candidate of fields) {
    if (isSelectableField(candidate)) {
      candidate.focus();
      return;
    }
  }

  // No field to focus: the container takes focus so keyboard input stays in
  // the dialog. It must not look focused to sighted users.
  if (!node.hasAttribute('tabindex')) {
    node.setAttribute('tabindex', '-1');
  }
  node.focus();
}

export const dialogFocus: Action<HTMLElement> = (node) => {
  // Remember what had focus before the dialog opened so it can be restored.
  const outside = document.activeElement;
  const remembered = outside instanceof HTMLElement && !node.contains(outside) ? outside : null;

  void tick().then(() => {
    requestAnimationFrame(() => {
      if (!node.isConnected) {
        return;
      }
      focusTarget(node);
    });
  });

  return {
    destroy() {
      if (remembered === null || !remembered.isConnected) {
        return;
      }
      const active = document.activeElement;
      if (
        active === null ||
        active === document.body ||
        (active instanceof Node && node.contains(active))
      ) {
        remembered.focus();
      }
    },
  };
};
