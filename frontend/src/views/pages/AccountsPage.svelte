<script lang="ts">
  import { onMount } from 'svelte';
  import type { AccountsDTO, Api, BankingDTO, PromptDTO, ShellDTO } from '../../lib/api';
  import type { LastTraceDTO } from '../../../bindings/github.com/MaMissaoui/Finglass/internal/bind/models';
  import { Icon, MessageBanner, PrimaryButton, SecondaryButton } from '../../lib/components';
  import { furtherAmountText, splitCurrencyAmounts } from '../../lib/currencyAmounts';
  import { languageFromCode, translate, type FormatArg, type Language } from '../../lib/i18n';
  import AccountDetail from './AccountDetail.svelte';
  import AccountPanel from './AccountPanel.svelte';
  import AccountsAddBankDialog from './AccountsAddBankDialog.svelte';
  import AccountsBankCard from './AccountsBankCard.svelte';
  import AccountsDialog from './AccountsDialog.svelte';
  import BankingConnectionDialog from './BankingConnectionDialog.svelte';
  import BankingHistoryDialog from './BankingHistoryDialog.svelte';
  import BankingInfoBanner from './BankingInfoBanner.svelte';
  import BankingPromptDialog from './BankingPromptDialog.svelte';

  let {
    api,
    dto,
  }: {
    api: Api;
    dto: ShellDTO;
  } = $props();

  let accounts = $state<AccountsDTO | null>(null);
  let banking = $state<BankingDTO | null>(null);
  let prompt = $state<PromptDTO | null>(null);
  let loadFailed = $state(false);
  let openMenu = $state<string | null>(null);

  const language = $derived<Language>(languageFromCode(dto.language));
  const pageErrorText = $derived(accounts?.errorText || banking?.errorText || '');
  const pageMessageText = $derived(accounts?.messageText || banking?.messageText || '');
  const panelPreview = $derived(
    import.meta.env.MODE === 'mock' &&
      new URLSearchParams(window.location.search).get('scenario') === 'accounts-panel',
  );

  function t(key: string, ...args: FormatArg[]): string {
    return translate(language, key, ...args);
  }

  onMount(() => {
    let disposed = false;
    const stopAccounts = api.onAccountsChanged((next) => {
      if (!disposed) {
        accounts = next;
      }
    });
    const stopBanking = api.onBankingChanged((next) => {
      if (!disposed) {
        banking = next;
      }
    });
    const stopPrompt = api.onBankingPrompt((next) => {
      if (!disposed) {
        prompt = next;
      }
    });

    void api
      .accountsState()
      .then((next) => {
        if (!disposed) {
          accounts = next;
        }
      })
      .catch(() => {
        if (!disposed) {
          loadFailed = true;
        }
      });

    void api
      .bankingState()
      .then((next) => {
        if (!disposed) {
          banking = next;
        }
      })
      .catch(() => {
        if (!disposed) {
          loadFailed = true;
        }
      });

    void api
      .bankingPrompt()
      .then((next) => {
        if (!disposed) {
          prompt = next;
        }
      })
      .catch(() => {
        if (!disposed) {
          loadFailed = true;
        }
      });

    return () => {
      disposed = true;
      stopAccounts();
      stopBanking();
      stopPrompt();
    };
  });

  async function run(action: () => Promise<AccountsDTO>): Promise<void> {
    try {
      accounts = await action();
    } catch {
      loadFailed = true;
    }
  }

  async function runBanking(action: () => Promise<BankingDTO>): Promise<void> {
    try {
      banking = await action();
    } catch {
      loadFailed = true;
    }
  }

  async function answer(action: () => Promise<void>): Promise<void> {
    try {
      await action();
    } catch {
      loadFailed = true;
    }
  }

  function closeTopLayer(): void {
    if (prompt !== null && prompt.kind !== '') {
      cancelPrompt();
      return;
    }
    if (accounts?.dialog.kind !== '' && accounts !== null) {
      void run(() => api.accountsCloseDialog());
      return;
    }
    if (accounts?.detailOpen === true && accounts !== null) {
      void run(() => api.accountsCloseDetail());
    }
  }

  function handlePointerDown(event: PointerEvent): void {
    if (openMenu === null) {
      return;
    }
    const target = event.target;
    if (!(target instanceof Element)) {
      return;
    }
    const owner = target.closest('[data-menu-key]');
    if (owner?.getAttribute('data-menu-key') === openMenu) {
      return;
    }
    openMenu = null;
  }

  function clearInfo(): void {
    if (banking !== null) {
      banking = { ...banking, infoText: '' };
    }
    void answer(() => api.bankingClearInfo());
  }

  function cancelPrompt(): void {
    if (prompt === null) {
      return;
    }
    const id = prompt.id;
    switch (prompt.kind) {
      case 'pin':
        void answer(() => api.bankingCancelPin(id));
        break;
      case 'tan':
        void answer(() => api.bankingCancelTan(id));
        break;
      case 'choice':
        void answer(() => api.bankingCancelChoice(id));
        break;
      case 'decoupled':
        void answer(() => api.bankingAnswerDecoupled(id, false));
        break;
      case 'product-id':
        void answer(() => api.bankingAnswerProductID(id, ''));
        break;
      default:
        break;
    }
  }

  function noteAmountTone(tone: string): string {
    if (tone === 'negative') {
      return 'negative';
    }
    if (tone === 'plain' || tone === 'zero') {
      return 'muted';
    }
    return '';
  }

  function toggleBank(bankID: number): void {
    void run(() => api.accountsToggleBank(bankID));
  }

  function openAddBank(): void {
    void runBanking(() => api.bankingOpenAddBank());
  }

  function syncBank(bankID: number): void {
    void runBanking(() => api.bankingStartSync(bankID));
  }

  function syncAll(): void {
    void runBanking(() => api.bankingStartSyncAll());
  }

  function bankMenu(bankID: number, action: string): void {
    void runBanking(() => api.bankingHandleBankMenu(bankID, action));
  }

  function traceFor(bankID: number): LastTraceDTO | null {
    return banking?.traces.find((trace) => trace.bankId === bankID) ?? null;
  }

  function openAddAccount(bankID: number): void {
    void run(() => api.accountsOpenAddAccount(bankID));
  }

  function openDetail(accountID: number): void {
    void run(() => api.accountsOpenDetail(accountID));
  }

  function openTransactions(accountID: number): void {
    void run(() => api.accountsOpenTransactions(accountID));
  }

  function openRename(accountID: number): void {
    void run(() => api.accountsOpenRename(accountID));
  }

  function openBalance(accountID: number): void {
    void run(() => api.accountsOpenBalance(accountID));
  }

  function forgetDeleted(accountID: number): void {
    void run(() => api.accountsForgetDeleted(accountID));
  }

  function openDeleteAccount(accountID: number): void {
    void run(() => api.accountsOpenDeleteAccount(accountID));
  }

  function selectRow(kind: string, groupKind: string, id: number, accountType: string): void {
    void run(() => api.accountsSelect(kind, groupKind, id, accountType));
  }

  function toggleGroup(kind: string, groupKind: string, id: number, accountType: string): void {
    void run(() => api.accountsToggleGroup(kind, groupKind, id, accountType));
  }

  function markRead(kind: string, groupKind: string, id: number, accountType: string): void {
    void run(() => api.accountsMarkRead(kind, groupKind, id, accountType));
  }
</script>

<svelte:window
  onkeydown={(event) => {
    if (event.key === 'Escape') {
      if (openMenu !== null) {
        openMenu = null;
        return;
      }
      closeTopLayer();
    }
  }}
  onpointerdown={handlePointerDown}
  onresize={() => {
    openMenu = null;
  }}
  onscroll={() => {
    openMenu = null;
  }}
/>

<div class="accounts-page" class:preview-mode={panelPreview} data-testid="accounts-page">
  {#if panelPreview && accounts !== null}
    <div class="preview" data-testid="accounts-panel-preview">
      <div class="preview-panel">
        <AccountPanel
          rows={accounts.panelRows}
          groups={accounts.groupChoices}
          filterText={accounts.filterText}
          shownText={accounts.shownText}
          {t}
          onFilter={(text) => run(() => api.accountsFilterChanged(text))}
          onSelect={selectRow}
          onToggle={toggleGroup}
          onMarkRead={markRead}
          onNewGroup={(name) => run(() => api.accountsNewGroup(name))}
          onRenameGroup={(id, name) => run(() => api.accountsRenameGroup(id, name))}
          onDeleteGroup={(id) => run(() => api.accountsDeleteGroup(id))}
          onMoveGroup={(id, up) => run(() => api.accountsMoveGroup(id, up))}
          onMoveAccount={(accountID, groupID) =>
            run(() => api.accountsMoveAccount(accountID, groupID))}
        />
      </div>
    </div>
  {:else if accounts === null}
    {#if loadFailed}
      <MessageBanner
        text={t('ErrorUnexpected')}
        isError
        dismissLabel={t('Dismiss')}
        ondismiss={() => (loadFailed = false)}
      />
    {:else}
      <div class="loading" aria-hidden="true"><span class="spinner"></span></div>
    {/if}
  {:else}
    {#if accounts.showContent}
      <div class="figures-row">
        <div class="figures">
          {#each accounts.figures as figure (figure.label)}
            {@const split = splitCurrencyAmounts(figure.values)}
            <div class="figure" data-testid="accounts-figure">
              <span class="figure-label">{figure.label}</span>
              <div class="figure-values">
                {#if split.main}
                  <span
                    class="figure-amount"
                    class:muted={noteAmountTone(split.main.tone) === 'muted'}
                    class:negative={noteAmountTone(split.main.tone) === 'negative'}
                  >
                    {split.main.text}
                  </span>
                {/if}
              </div>
              {#if split.further.length > 0}
                <div class="figure-further" data-testid="accounts-figure-further">
                  {#each split.further as amount (amount.text)}
                    <span
                      class:muted={noteAmountTone(amount.tone) === 'muted'}
                      class:negative={noteAmountTone(amount.tone) === 'negative'}
                    >
                      {furtherAmountText(amount.text)}
                    </span>
                  {/each}
                </div>
              {/if}
            </div>
          {/each}
        </div>

        {#if banking !== null && banking.syncAllVisible && banking.syncControlsVisible}
          <div class="sync-all">
            {#if banking.syncAllText !== ''}
              <span class="sync-status" role="status">
                <span class="spinner" aria-hidden="true"></span>
                <span>{banking.syncAllText}</span>
              </span>
            {:else}
              <SecondaryButton
                text={t('SyncAll')}
                icon="refresh"
                enabled={banking.syncAllEnabled}
                tooltip={banking.onlineSyncNote}
                onclick={syncAll}
              />
            {/if}
          </div>
        {/if}

        <PrimaryButton
          text={t('AddBank')}
          icon="add"
          enabled={banking === null || !banking.busy}
          onclick={openAddBank}
        />
      </div>
    {/if}

    {#if banking !== null && banking.onlineSyncNote !== ''}
      <div class="note">
        <span class="note-icon"><Icon name="info" size={20} /></span>
        <p>{banking.onlineSyncNote}</p>
      </div>
    {/if}

    {#if pageErrorText !== '' || pageMessageText !== ''}
      <MessageBanner
        text={pageErrorText !== '' ? pageErrorText : pageMessageText}
        isError={pageErrorText !== ''}
        dismissLabel={t('Dismiss')}
        ondismiss={() => {
          void run(() => api.accountsDismissMessage());
          void runBanking(() => api.bankingClearMessages());
        }}
      />
    {/if}

    {#if accounts.loading && !accounts.hasContent}
      <div class="loading" aria-hidden="true"><span class="spinner"></span></div>
    {:else if !accounts.loading && !accounts.hasContent}
      <div class="empty" data-testid="accounts-empty">
        <svg class="empty-icon" viewBox="0 0 64 56" aria-hidden="true">
          <path
            d="M 8 24 L 32 8 L 56 24 Z M 14 24 L 14 48 L 20 48 L 20 24 Z M 26 24 L 26 48 L 32 48 L 32 24 Z M 38 24 L 38 48 L 44 48 L 44 24 Z M 50 24 L 50 48 L 56 48 L 56 24 Z M 8 48 L 56 48 L 56 54 L 8 54 Z"
          ></path>
        </svg>
        <h2>{t('NoBanksYet')}</h2>
        <p>{t('NoBanksDescription')}</p>
        <PrimaryButton
          text={t('AddBank')}
          icon="add"
          enabled={banking === null || !banking.busy}
          onclick={openAddBank}
        />
      </div>
    {:else}
      <div class="cards" onscroll={() => (openMenu = null)}>
        {#each accounts.bankCards as card (card.bankId)}
          <AccountsBankCard
            {card}
            {t}
            connectionTest={banking?.connectionTest?.bankId === card.bankId
              ? banking.connectionTest
              : null}
            lastTrace={traceFor(card.bankId)}
            syncControlsVisible={banking?.syncControlsVisible ?? false}
            menuKey={openMenu}
            onMenuChange={(key) => (openMenu = key)}
            onToggle={toggleBank}
            onSync={syncBank}
            onAddAccount={openAddAccount}
            onOpenDetail={openDetail}
            onOpenTransactions={openTransactions}
            onOpenRename={openRename}
            onOpenBalance={openBalance}
            onForgetDeleted={forgetDeleted}
            onOpenDeleteAccount={openDeleteAccount}
            onBankMenu={bankMenu}
            onSaveTrace={(bankID) => void runBanking(() => api.bankingSaveConnectionTrace(bankID))}
          />
        {/each}
      </div>
    {/if}

    {#if accounts.dialog.kind !== ''}
      {#key `${accounts.dialog.kind}:${accounts.dialog.bankId}:${accounts.dialog.accountId}`}
        {#if accounts.dialog.kind === 'add-bank'}
          <AccountsAddBankDialog
            {api}
            dialog={accounts.dialog}
            {t}
            onClose={() => run(() => api.accountsCloseDialog())}
            onSubmitOffline={(name) => run(() => api.accountsSubmitAddBank(name))}
            onSubmitOnline={(name, blz, bic, userID, serverURL) =>
              runBanking(() => api.bankingSubmitAddOnlineBank(name, blz, bic, userID, serverURL))}
          />
        {:else if accounts.dialog.kind === 'connection'}
          <BankingConnectionDialog
            dialog={accounts.dialog}
            {t}
            onClose={() => run(() => api.accountsCloseDialog())}
            onForgetPin={(bankID) => runBanking(() => api.bankingForgetPin(bankID))}
            onSave={(bankID, name, blz, userID, serverURL, pinForgetAfter) =>
              runBanking(() =>
                api.bankingSubmitConnection(bankID, name, blz, userID, serverURL, pinForgetAfter),
              )}
          />
        {:else if accounts.dialog.kind === 'history'}
          <BankingHistoryDialog
            dialog={accounts.dialog}
            {t}
            onClose={() => run(() => api.accountsCloseDialog())}
            onClear={(bankID) => runBanking(() => api.bankingClearHistory(bankID))}
            onFetch={(bankID, date) => runBanking(() => api.bankingSubmitHistory(bankID, date))}
          />
        {:else}
          <AccountsDialog
            dialog={accounts.dialog}
            typeChoices={accounts.typeChoices}
            currencyCodes={accounts.currencyCodes}
            {t}
            onClose={() => run(() => api.accountsCloseDialog())}
            onAddBank={(name) => run(() => api.accountsSubmitAddBank(name))}
            onAddAccount={(bankID, name, identifier, accountType, currency, balance) =>
              run(() =>
                api.accountsSubmitAddAccount(
                  bankID,
                  name,
                  identifier,
                  accountType,
                  currency,
                  balance,
                ),
              )}
            onBalance={(accountID, balance, accountType) =>
              run(() => api.accountsSubmitBalance(accountID, balance, accountType))}
            onRename={(accountID, name) => run(() => api.accountsSubmitRename(accountID, name))}
            onDeleteAccount={(accountID) => run(() => api.accountsConfirmDeleteAccount(accountID))}
            onDeleteBank={(bankID) => run(() => api.accountsConfirmDeleteBank(bankID))}
          />
        {/if}
      {/key}
    {/if}

    {#if accounts.detailOpen}
      <AccountDetail
        {accounts}
        daysChoices={accounts.daysChoices}
        dayLabels={accounts.dayLabels}
        {t}
        onSelectDays={(accountID, days) => run(() => api.accountsSelectDays(accountID, days))}
        onClose={() => run(() => api.accountsCloseDetail())}
        onRename={openRename}
      />
    {/if}

    {#if prompt !== null && prompt.kind !== ''}
      {#key prompt.id}
        <BankingPromptDialog
          {prompt}
          {t}
          onAnswerPin={(id, pin, remember) => answer(() => api.bankingAnswerPin(id, pin, remember))}
          onCancelPin={(id) => answer(() => api.bankingCancelPin(id))}
          onAnswerTan={(id, tan) => answer(() => api.bankingAnswerTan(id, tan))}
          onCancelTan={(id) => answer(() => api.bankingCancelTan(id))}
          onAnswerChoice={(id, choice) => answer(() => api.bankingAnswerChoice(id, choice))}
          onCancelChoice={(id) => answer(() => api.bankingCancelChoice(id))}
          onAnswerProductID={(id, value) => answer(() => api.bankingAnswerProductID(id, value))}
          onCancelProductID={(id) => answer(() => api.bankingAnswerProductID(id, ''))}
          onAnswerDecoupled={(id, confirmed) =>
            answer(() => api.bankingAnswerDecoupled(id, confirmed))}
        />
      {/key}
    {/if}

    {#if banking !== null && banking.infoText !== ''}
      <BankingInfoBanner text={banking.infoText} {t} onClose={clearInfo} />
    {/if}
  {/if}
</div>

<style>
  .accounts-page {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 16px;
    height: 100%;
    min-height: 0;
    overflow: hidden;
    padding: 24px;
    background: var(--color-background);
  }

  .accounts-page.preview-mode {
    gap: 0;
    padding: 0;
  }

  .figures-row {
    display: flex;
    flex: none;
    align-items: flex-start;
    gap: 32px;
  }

  .figures {
    display: flex;
    flex: 1;
    min-width: 0;
    align-items: flex-start;
    gap: 32px;
  }

  .sync-all {
    display: flex;
    flex: none;
    align-items: center;
  }

  .sync-status {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--color-muted-text);
    font-size: var(--type-body-small-size);
    font-weight: var(--type-body-small-weight);
    white-space: nowrap;
  }

  .sync-status .spinner {
    width: 18px;
    height: 18px;
    border-width: 2px;
  }

  .figure {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .figure-label {
    overflow: hidden;
    color: var(--color-muted-text);
    font-size: var(--type-label-small-size);
    font-weight: var(--type-label-small-weight);
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .figure-values {
    display: flex;
    min-width: 0;
    align-items: center;
    gap: 8px;
  }

  .figure-amount {
    display: block;
    overflow: hidden;
    color: var(--color-text);
    font-size: var(--type-amount-size);
    font-weight: var(--type-amount-weight);
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .figure-amount.muted {
    color: var(--color-muted-text);
  }

  .figure-amount.negative {
    color: var(--color-error);
  }

  .figure-further {
    overflow: hidden;
    color: var(--color-muted-text);
    font-size: var(--type-label-small-size);
    font-weight: var(--type-label-small-weight);
    line-height: 1.2;
    white-space: nowrap;
    text-overflow: ellipsis;
  }

  .figure-further span + span {
    margin-left: var(--space-xs);
  }

  .figure-further span {
    color: var(--color-text);
  }

  .figure-further span.muted {
    color: var(--color-muted-text);
  }

  .figure-further span.negative {
    color: var(--color-error);
  }

  @media (max-width: 960px) {
    .figures-row {
      gap: 16px;
    }

    .figures {
      gap: 16px;
    }
  }

  .note {
    display: flex;
    flex: none;
    align-items: center;
    gap: 12px;
    padding: 12px;
    border: 1px solid var(--color-divider);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
  }

  .note-icon {
    display: inline-flex;
    flex: none;
    color: var(--color-muted-text);
  }

  .note p {
    flex: 1;
    margin: 0;
    color: var(--color-muted-text);
    font-size: var(--type-body-size);
    font-weight: var(--type-body-weight);
    line-height: 1.35;
  }

  .cards {
    display: flex;
    flex: 1;
    min-height: 0;
    flex-direction: column;
    gap: 16px;
    overflow-y: auto;
    padding-right: 2px;
  }

  .empty {
    display: flex;
    flex: 1;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    text-align: center;
  }

  .empty-icon {
    width: 64px;
    height: 56px;
    fill: var(--color-muted-text);
  }

  .empty h2 {
    margin: 0;
    color: var(--color-text);
    font-size: var(--type-title-large-size);
    font-weight: var(--type-title-large-weight);
  }

  .empty p {
    width: min(620px, 100%);
    margin: 0;
    color: var(--color-muted-text);
    font-size: var(--type-body-size);
    font-weight: var(--type-body-weight);
    line-height: 1.45;
  }

  .loading {
    display: flex;
    flex: 1;
    align-items: center;
    justify-content: center;
  }

  .spinner {
    display: block;
    width: 32px;
    height: 32px;
    border: 3px solid var(--color-divider);
    border-top-color: var(--color-primary);
    border-radius: 50%;
    animation: spin 900ms linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  .preview {
    display: flex;
    flex: none;
    align-items: flex-start;
    justify-content: center;
    width: 360px;
    height: 720px;
    padding: 24px 20px;
    background: var(--color-background);
  }

  .preview-panel {
    display: flex;
    width: 320px;
    height: 672px;
  }

  .preview-panel :global(.panel) {
    flex: 1;
  }
</style>
