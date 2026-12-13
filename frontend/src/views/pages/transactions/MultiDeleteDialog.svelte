<script lang="ts">
  import { dialogFocus } from '../../../lib/actions';
  import { PrimaryButton, TextButton } from '../../../lib/components';
  import type { MultiDeleteRowDTO } from '../../../lib/api';

  let {
    title,
    range,
    totals,
    rows,
    more,
    t,
    onConfirm,
    onCancel,
  }: {
    title: string;
    range: string;
    totals: string;
    rows: MultiDeleteRowDTO[];
    more: string;
    t: (key: string) => string;
    onConfirm: () => void;
    onCancel: () => void;
  } = $props();
</script>

<div class="scrim" data-testid="multi-delete-dialog">
  <div class="modal" role="dialog" aria-modal="true" aria-label={title} use:dialogFocus>
    <h2>{title}</h2>
    <p class="range">{range}</p>
    {#if rows.length > 0}
      <table class="bookings">
        <tbody>
          {#each rows as row, index (index)}
            <tr>
              <td class="date">{row.date}</td>
              <td class="description" title={row.description}>{row.description}</td>
              <td class="amount" class:income={row.income}>{row.amount}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    {#if more !== ''}
      <p class="more">{more}</p>
    {/if}
    {#if totals !== ''}
      <div class="total">
        <span class="total-label">{t('DeleteSelectionNet')}</span>
        <span class="total-value">{totals}</span>
      </div>
    {/if}
    <p class="hint">{t('DeleteSyncedHint')}</p>
    <div class="actions dialog-actions">
      <TextButton text={t('Cancel')} onclick={onCancel} />
      <PrimaryButton text={t('Delete')} destructive onclick={onConfirm} />
    </div>
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 90;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
    background: var(--color-scrim);
  }

  .modal {
    display: flex;
    width: min(560px, 100%);
    max-height: 100%;
    flex-direction: column;
    gap: 16px;
    padding: 24px;
    overflow-y: auto;
    border-radius: var(--radius-dialog);
    background: var(--color-surface);
    color: var(--color-text);
    box-shadow: var(--shadow-dialog);
  }

  /* The dialog container takes focus when it has no field; that focus state
     is for keyboard users only and must not show. */
  .modal:focus {
    outline: none;
  }

  h2 {
    margin: 0;
    color: var(--color-text);
    font-size: var(--type-title-large-size);
    font-weight: var(--type-title-large-weight);
    line-height: 1.25;
  }

  .range {
    margin: 0;
    color: var(--color-text);
    font-size: var(--type-label-size);
    font-weight: var(--type-label-weight);
  }

  .bookings {
    width: 100%;
    border-collapse: collapse;
    table-layout: fixed;
  }

  .bookings td {
    padding: 2px 0;
    vertical-align: baseline;
  }

  .date {
    width: 88px;
    color: var(--color-muted-text);
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
    white-space: nowrap;
  }

  .description {
    overflow: hidden;
    color: var(--color-text);
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .amount {
    width: 100px;
    color: var(--color-money-out);
    font-size: var(--type-body-size);
    font-weight: var(--type-title-small-weight);
    font-variant-numeric: tabular-nums;
    text-align: right;
    white-space: nowrap;
  }

  .amount.income {
    color: var(--color-money-in);
  }

  .total {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 16px;
    padding-top: 8px;
    border-top: 1px solid var(--color-divider);
  }

  .total-label {
    color: var(--color-muted-text);
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
  }

  .total-value {
    color: var(--color-text);
    font-size: var(--type-body-size);
    font-weight: var(--type-title-small-weight);
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  .more,
  .hint {
    margin: 0;
    color: var(--color-muted-text);
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
    line-height: 1.4;
  }

  .actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 12px;
  }
</style>
