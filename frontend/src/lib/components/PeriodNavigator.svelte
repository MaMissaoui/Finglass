<script lang="ts">
  import Icon from './Icon.svelte';

  let {
    title,
    titleSamples = [],
    previousEnabled = true,
    nextEnabled = true,
    previousLabel,
    nextLabel,
    titleHasMenu = false,
    onprevious,
    onnext,
    ontitleclicked,
  }: {
    title: string;
    /** Every label the title can take; the title slot widens to the widest one. */
    titleSamples?: string[];
    previousEnabled?: boolean;
    nextEnabled?: boolean;
    previousLabel: string;
    nextLabel: string;
    titleHasMenu?: boolean;
    onprevious?: () => void;
    onnext?: () => void;
    ontitleclicked?: () => void;
  } = $props();
</script>

{#snippet titleContent()}
  <span class="slot">
    <!-- The visible title and every sample share one grid cell, so the cell is
         as wide as the widest of them and the arrows never move. The samples
         are invisible, unfocusable and kept out of the accessibility tree. -->
    <span class="labels">
      <span class="label">{title}</span>
      {#each titleSamples as sample, index (index)}
        <span class="sample" aria-hidden="true">{sample}</span>
      {/each}
    </span>
    {#if titleHasMenu}
      <Icon name="arrow_drop_down" size={16} />
    {/if}
  </span>
{/snippet}

<div class="period">
  <button
    type="button"
    tabindex="0"
    class="arrow"
    disabled={!previousEnabled}
    aria-label={previousLabel}
    title={previousLabel}
    onclick={() => onprevious?.()}
  >
    <Icon name="keyboard_arrow_left" size={20} />
  </button>

  {#if titleHasMenu}
    <button
      type="button"
      tabindex="0"
      class="title title-button"
      aria-label={title}
      onclick={() => ontitleclicked?.()}
    >
      {@render titleContent()}
    </button>
  {:else}
    <span class="title">{@render titleContent()}</span>
  {/if}

  <button
    type="button"
    tabindex="0"
    class="arrow"
    disabled={!nextEnabled}
    aria-label={nextLabel}
    title={nextLabel}
    onclick={() => onnext?.()}
  >
    <Icon name="keyboard_arrow_right" size={20} />
  </button>
</div>

<style>
  .period {
    display: inline-flex;
    align-items: center;
    gap: var(--space-sm);
    height: var(--size-control-height-large);
    min-width: 0;
    max-width: 100%;
  }

  .arrow {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex: none;
    width: var(--size-control-height-large);
    height: var(--size-control-height-large);
    padding: 0;
    border: 1px solid var(--color-divider);
    border-radius: 50%;
    background: transparent;
    color: var(--color-primary);
    cursor: pointer;
  }

  .arrow:hover:not(:disabled) {
    background: var(--color-control-fill);
  }

  .arrow:disabled {
    color: var(--color-muted-text);
    opacity: 0.4;
    cursor: default;
  }

  .arrow:focus-visible {
    outline: 2px solid var(--color-primary);
    outline-offset: 2px;
  }

  .title {
    display: inline-flex;
    align-items: center;
    flex: 0 1 auto;
    min-width: 0;
    height: var(--size-control-height-large);
    padding: 0 var(--space-xs);
    border: 0;
    background: transparent;
    color: var(--color-text);
    font-family: var(--font-sans);
    font-size: var(--type-figure-size);
    font-weight: var(--type-figure-weight);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
  }

  .slot {
    display: inline-flex;
    align-items: center;
    gap: var(--space-xs);
    min-width: 0;
    max-width: 100%;
  }

  .labels {
    display: inline-grid;
    grid-template-columns: minmax(0, auto);
    align-items: center;
    min-width: 0;
    max-width: 100%;
  }

  .label,
  .sample {
    grid-area: 1 / 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .sample {
    visibility: hidden;
  }

  .title-button {
    cursor: pointer;
    border-radius: var(--radius-control);
  }

  .title-button:hover {
    background: var(--color-background);
  }

  .title-button :global(.icon) {
    color: var(--color-muted-text);
  }

  .title-button:focus-visible {
    outline: 2px solid var(--color-primary);
    outline-offset: 2px;
  }
</style>
