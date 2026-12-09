<script lang="ts">
  import { page } from '$app/stores';

  const status = $derived($page.status ?? 500);
  const message = $derived($page.error?.message ?? 'Something went wrong');
</script>

<svelte:head>
  <title>Error | Travel App</title>
</svelte:head>

<div class="error-page">
  <div class="error-plate">
    <h1>{status}</h1>
    <p class="status-label">
      {#if status === 404}
        Page not found
      {:else if status === 500}
        Server error
      {:else}
        {message}
      {/if}
    </p>
    {#if status === 404}
      <p class="hint">The page you’re looking for doesn’t exist or has been moved.</p>
    {:else}
      <p class="hint">We’re sorry, something went wrong on our end. Please try again later.</p>
    {/if}
    <a href="/" class="back-link">Back to home</a>
  </div>
</div>

<style>
  .error-page {
    max-width: 520px;
    margin: var(--space-2xl) auto;
    padding: 0 var(--space-md);
  }

  .error-plate {
    border: var(--rule-bar) solid var(--color-ink);
    background: var(--color-paper-3);
    padding: var(--space-xl);
    text-align: left;
  }

  h1 {
    font-size: var(--text-3xl);
    font-weight: 800;
    margin: 0 0 var(--space-xs) 0;
    color: var(--color-ink);
  }

  .status-label {
    font-size: var(--text-lg);
    font-weight: 800;
    margin: 0 0 var(--space-xs) 0;
    color: var(--color-ink);
  }

  .hint {
    color: var(--color-ink-2);
    font-size: var(--text-sm);
    margin: 0 0 var(--space-lg) 0;
  }

  .back-link {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    padding: var(--space-xs) var(--space-md);
    background: var(--color-accent);
    border: var(--rule-bar) solid var(--color-accent);
    color: var(--color-accent-ink);
    border-radius: var(--radius-card);
    text-decoration: none;
    font-weight: 800;
    font-size: var(--text-sm);
    transition: background-color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .back-link:hover {
      background: var(--color-accent-hover);
      border-color: var(--color-accent-hover);
    }
  }
</style>
