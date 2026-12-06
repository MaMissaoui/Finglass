<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';

  const generatedId = $props.id();

  let {
    id = generatedId,
    label,
    labelPrefix = '',
    value,
    options,
    enabled = true,
    error = false,
    onchosen,
    onvaluechosen,
  }: {
    id?: string;
    label: string;
    labelPrefix?: string;
    value: string;
    options: string[];
    enabled?: boolean;
    error?: boolean;
    onchosen?: (index: number) => void;
    onvaluechosen?: (value: string) => void;
  } = $props();

  let open = $state(false);
  let active = $state(0);
  let wrapper: HTMLDivElement;
  let trigger: HTMLButtonElement;

  const selectedIndex = $derived(options.indexOf(value));
  const menuId = $derived(`${id}-menu`);
  const accessibleName = $derived(
    labelPrefix !== '' ? `${labelPrefix}${value}` : `${label}: ${value}`,
  );
  const floating = $derived(value !== '' || open || error);

  function openMenu(): void {
    if (!enabled || options.length === 0) {
      return;
    }
    active = selectedIndex >= 0 ? selectedIndex : 0;
    open = true;
    trigger?.focus();
  }

  function closeMenu(): void {
    open = false;
  }

  function onwindowkeydown(event: KeyboardEvent): void {
    if (open && event.key === 'Escape') {
      event.preventDefault();
      closeMenu();
    }
  }

  function choose(index: number): void {
    if (index < 0 || index >= options.length) {
      return;
    }
    const option = options[index];
    closeMenu();
    onchosen?.(index);
    if (option !== undefined) {
      onvaluechosen?.(option);
    }
  }

  function onkeydown(event: KeyboardEvent): void {
    if (!open) {
      if (event.key === 'Enter' || event.key === ' ' || event.key === 'ArrowDown') {
        event.preventDefault();
        openMenu();
      }
      return;
    }

    if (event.key === 'Escape') {
      event.preventDefault();
      closeMenu();
    } else if (event.key === 'ArrowDown') {
      event.preventDefault();
      active = Math.min(active + 1, options.length - 1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      active = Math.max(active - 1, 0);
    } else if (event.key === 'Home') {
      event.preventDefault();
      active = 0;
    } else if (event.key === 'End') {
      event.preventDefault();
      active = options.length - 1;
    } else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      choose(active);
    } else if (event.key === 'Tab') {
      closeMenu();
    }
  }

  onMount(() => {
    const onpointerdown = (event: PointerEvent): void => {
      if (wrapper && !wrapper.contains(event.target as Node)) {
        closeMenu();
      }
    };
    document.addEventListener('pointerdown', onpointerdown);
    return () => document.removeEventListener('pointerdown', onpointerdown);
  });
</script>

<svelte:window onkeydown={onwindowkeydown} />

<div class="outlined-field" bind:this={wrapper}>
  <div class="field" class:error class:disabled={!enabled} class:open>
    <label for={id} class:floating>{label}</label>
    <button
      bind:this={trigger}
      {id}
      type="button"
      class="trigger"
      aria-haspopup="listbox"
      aria-expanded={open}
      aria-controls={open ? menuId : undefined}
      aria-label={accessibleName}
      disabled={!enabled}
      onclick={() => (open ? closeMenu() : openMenu())}
      {onkeydown}
    >
      <span class="value">{value}</span>
      <Icon name="arrow_drop_down" size={20} />
    </button>
  </div>

  {#if open}
    <ul class="menu" id={menuId} role="listbox" aria-label={accessibleName}>
      {#each options as option, index (option)}
        <li
          role="option"
          class="option"
          class:active={index === active}
          class:selected={index === selectedIndex}
          aria-selected={index === selectedIndex}
          tabindex="-1"
          onmouseenter={() => (active = index)}
          onclick={() => choose(index)}
          onkeydown={(event) => {
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              choose(index);
            }
          }}
        >
          {option}
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .outlined-field {
    position: relative;
    display: flex;
    min-width: 0;
    flex-direction: column;
  }

  .field {
    position: relative;
    height: var(--size-field-height);
    border: 1px solid var(--color-control-border);
    border-radius: var(--radius-field);
    background: var(--color-surface);
  }

  .field:focus-within {
    border-color: var(--color-primary);
    box-shadow: inset 0 0 0 1px var(--color-primary);
  }

  .field.error {
    border-color: var(--color-error);
  }

  .field.error:focus-within {
    box-shadow: inset 0 0 0 1px var(--color-error);
  }

  .field.disabled {
    opacity: 0.55;
  }

  label {
    position: absolute;
    z-index: 1;
    left: 12px;
    top: 50%;
    transform: translateY(-50%);
    padding: 0 4px;
    background: var(--color-surface);
    color: var(--color-muted-text);
    font-size: var(--type-body-size);
    font-weight: var(--type-body-weight);
    pointer-events: none;
    transition:
      top 120ms ease,
      font-size 120ms ease;
  }

  /* A floating label sits on the top border: the page shows above the border
     and the field below it, so its background is split to match both. */
  label.floating {
    top: 0;
    background: linear-gradient(
      to bottom,
      var(--field-label-background, var(--color-surface)) 50%,
      var(--color-surface) 50%
    );
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
  }

  .field:focus-within label {
    color: var(--color-primary);
  }

  .field.error label {
    color: var(--color-error);
  }

  .trigger {
    position: absolute;
    inset: 16px;
    display: flex;
    width: calc(100% - 32px);
    height: 24px;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 0;
    border: 0;
    outline: none;
    background: transparent;
    color: var(--color-text);
    font-family: var(--font-sans);
    font-size: var(--type-body-size);
    font-weight: var(--type-body-weight);
    text-align: left;
    cursor: pointer;
  }

  .trigger:disabled {
    cursor: default;
  }

  .trigger :global(.icon) {
    flex: none;
    color: var(--color-muted-text);
  }

  .value {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .menu {
    position: absolute;
    z-index: 20;
    top: calc(100% + 4px);
    left: 0;
    width: max(100%, 220px);
    max-height: 320px;
    margin: 0;
    padding: 0;
    overflow-y: auto;
    list-style: none;
    background: var(--color-surface);
    border: 1px solid var(--color-divider);
    border-radius: var(--radius-menu);
    box-shadow: var(--shadow-menu);
  }

  .option {
    display: flex;
    align-items: center;
    height: 36px;
    padding: 0 12px;
    color: var(--color-text);
    font-size: var(--type-body-size);
    font-weight: var(--type-body-weight);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    cursor: pointer;
  }

  .option.active {
    background: var(--color-background);
    color: var(--color-primary);
  }

  .option.selected {
    font-weight: var(--type-label-weight);
  }
</style>
