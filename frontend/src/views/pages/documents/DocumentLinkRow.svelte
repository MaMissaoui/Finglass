<script lang="ts">
  import type { DocumentLinkRowDTO } from '../../../lib/api';
  import { Badge, TextButton } from '../../../lib/components';

  let {
    row,
    t,
    onlink,
  }: {
    row: DocumentLinkRowDTO;
    t: (key: string) => string;
    onlink: (id: number) => void;
  } = $props();

  const metaParts = $derived(row.meta.split(' · '));
  const metaDate = $derived(metaParts[0] ?? '');
  const metaAmount = $derived(metaParts.length > 1 ? metaParts.slice(1).join(' · ') : '');
</script>

<div class="row">
  <span class="text">
    <span class="title">{row.title}</span>
    <span class="meta">
      <span class="meta-date">{metaDate}</span>
      {#if metaAmount !== ''}
        <span class="meta-amount">{metaAmount}</span>
      {/if}
    </span>
  </span>
  <span class="actions">
    {#if row.badge !== ''}
      <Badge text={row.badge} positive />
    {/if}
    <TextButton text={t('Link')} onclick={() => onlink(row.id)} />
  </span>
</div>

<style>
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px 6px;
    min-width: 0;
    min-height: 44px;
    padding: 4px 0;
  }

  /* The text keeps room for date and amount; in a narrow panel the badge and
     the Link button wrap below it instead of squeezing it. */
  .text {
    display: flex;
    flex: 1 1 200px;
    min-width: 0;
    flex-direction: column;
    gap: 2px;
  }

  .title {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
    color: var(--color-text);
    font-size: var(--type-body-size);
    font-weight: var(--type-body-weight);
  }

  .meta {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    color: var(--color-muted-text);
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
  }

  .meta-date {
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .meta-amount {
    flex: none;
    margin-left: auto;
    white-space: nowrap;
  }

  .actions {
    display: flex;
    flex: none;
    align-items: center;
    gap: 6px;
    margin-left: auto;
  }
</style>
