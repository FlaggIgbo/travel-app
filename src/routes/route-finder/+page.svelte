<script lang="ts">
  interface RouteOption {
    mode: string;
    summary: string;
    duration: string;
    estimatedCost: string;
  }

  interface ChatMessage {
    id: string;
    role: 'user' | 'assistant';
    text: string;
    options?: RouteOption[];
  }

  let input = $state('');
  let loading = $state(false);
  let messages = $state<ChatMessage[]>([
    {
      id: 'welcome',
      role: 'assistant',
      text: 'Hi! Ask me about any trip and I will suggest routing options across flights, trains, buses, and multi-modal connections.',
      options: [
        {
          mode: 'Train',
          summary: 'High-speed rail city-center to city-center',
          duration: '2h 15m – 3h 30m',
          estimatedCost: '$65 – $180'
        },
        {
          mode: 'Flight',
          summary: 'Direct regional or mainline flight',
          duration: '1h 15m (+ airport transit)',
          estimatedCost: '$110 – $290'
        }
      ]
    }
  ]);

  const sampleQuestions = [
    'Best way from NYC to Boston without flying?',
    'Fastest route from Paris to London?',
    'Cheapest option from Seattle to Vancouver?'
  ];

  /**
   * FUNCTION STUB: Generate AI routing options for a user question.
   *
   * TODO(route-finder-ai):
   *  1. Connect to a backend endpoint (e.g. POST /api/llm/routes/chat) with streaming support.
   *  2. Combine live transit schedules (flights, Amtrak/Eurostar, intercity buses).
   */
  function buildRouteReply(question: string): { text: string; options: RouteOption[] } {
    const q = question.toLowerCase();

    if (q.includes('nyc') || q.includes('new york') || q.includes('boston')) {
      return {
        text: 'For New York to Boston, rail is usually the smoothest city-center option, while intercity buses offer the lowest fare:',
        options: [
          {
            mode: 'Train (Amtrak Acela / Northeast Regional)',
            summary: 'NY Penn Station → Boston South Station (direct)',
            duration: '3h 40m – 4h 15m',
            estimatedCost: '$58 – $175'
          },
          {
            mode: 'Bus (FlixBus / Greyhound)',
            summary: 'Midtown / Port Authority → Boston South Station',
            duration: '4h 30m – 5h 15m',
            estimatedCost: '$22 – $45'
          },
          {
            mode: 'Flight (Delta / JetBlue)',
            summary: 'JFK or LGA → BOS (plus airport security & transfers)',
            duration: '1h 15m flight (~3h 30m door-to-door)',
            estimatedCost: '$115 – $240'
          }
        ]
      };
    }

    if (q.includes('paris') || q.includes('london')) {
      return {
        text: 'For Paris to London, Eurostar through the Channel Tunnel is fastest door-to-door:',
        options: [
          {
            mode: 'Train (Eurostar)',
            summary: 'Paris Gare du Nord → London St Pancras Intl',
            duration: '2h 16m',
            estimatedCost: '$85 – $210'
          },
          {
            mode: 'Flight',
            summary: 'CDG / ORY → LHR / LGW',
            duration: '1h 20m flight (~4h door-to-door)',
            estimatedCost: '$95 – $230'
          },
          {
            mode: 'Coach + Ferry / Tunnel',
            summary: 'Paris Bercy → London Victoria Coach Station',
            duration: '7h 30m – 9h',
            estimatedCost: '$35 – $65'
          }
        ]
      };
    }

    if (q.includes('seattle') || q.includes('vancouver')) {
      return {
        text: 'Here are the main routing options between Seattle and Vancouver:',
        options: [
          {
            mode: 'Train (Amtrak Cascades)',
            summary: 'King Street Station → Pacific Central Station (coastal route)',
            duration: '4h 00m',
            estimatedCost: '$42 – $75'
          },
          {
            mode: 'Bus (FlixBus / Greyhound)',
            summary: 'Seattle Downtown → Vancouver Pacific Central',
            duration: '3h 45m – 4h 30m',
            estimatedCost: '$28 – $48'
          },
          {
            mode: 'Flight',
            summary: 'SEA → YVR (nonstop)',
            duration: '55m flight (~3h door-to-door)',
            estimatedCost: '$140 – $260'
          }
        ]
      };
    }

    return {
      text: `Here are recommended routing options for "${question.trim()}":`,
      options: [
        {
          mode: 'Direct Flight',
          summary: 'Fastest for distances over 400 miles / 650 km',
          duration: '1h 30m – 4h flight',
          estimatedCost: '$120 – $380'
        },
        {
          mode: 'Intercity Rail',
          summary: 'Best city-center convenience for regional corridors',
          duration: '2h – 5h',
          estimatedCost: '$45 – $160'
        },
        {
          mode: 'Express Bus',
          summary: 'Most budget-friendly option with flexible departures',
          duration: '3h – 7h',
          estimatedCost: '$20 – $60'
        }
      ]
    };
  }

  async function sendMessage(promptOverride?: string) {
    const text = (promptOverride ?? input).trim();
    if (!text || loading) return;

    messages = [
      ...messages,
      {
        id: `u-${Date.now()}`,
        role: 'user',
        text
      }
    ];
    if (!promptOverride) {
      input = '';
    }

    loading = true;
    await new Promise((resolve) => setTimeout(resolve, 200));

    const reply = buildRouteReply(text);
    messages = [
      ...messages,
      {
        id: `a-${Date.now()}`,
        role: 'assistant',
        text: reply.text,
        options: reply.options
      }
    ];
    loading = false;
  }

  function handleKeydown(event: KeyboardEvent) {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      sendMessage();
    }
  }
</script>

<svelte:head>
  <title>Route Finder | Travel App</title>
</svelte:head>

<section class="route-finder-page">
  <header class="page-header">
    <div>
      <h1>Route Finder</h1>
      <p class="subtitle">
        Ask the AI assistant for routing options across flights, trains, buses, and multi-modal connections.
      </p>
    </div>
  </header>

  <div class="chips-row" aria-label="Sample route questions">
    {#each sampleQuestions as sample}
      <button type="button" class="prompt-chip" onclick={() => sendMessage(sample)}>
        {sample}
      </button>
    {/each}
  </div>

  <div class="chat-card">
    <div class="messages-list" aria-live="polite">
      {#each messages as msg (msg.id)}
        <div class="message-row" class:user={msg.role === 'user'} class:assistant={msg.role === 'assistant'}>
          <div class="message-bubble">
            <div class="message-role">{msg.role === 'user' ? 'You' : 'AI Route Assistant'}</div>
            <p class="message-text">{msg.text}</p>

            {#if msg.options && msg.options.length > 0}
              <div class="options-grid">
                {#each msg.options as opt}
                  <div class="option-card">
                    <div class="option-mode">{opt.mode}</div>
                    <div class="option-summary">{opt.summary}</div>
                    <div class="option-meta">
                      <span>{opt.duration}</span>
                      <span class="option-cost">{opt.estimatedCost}</span>
                    </div>
                  </div>
                {/each}
              </div>
            {/if}
          </div>
        </div>
      {/each}

      {#if loading}
        <div class="message-row assistant">
          <div class="message-bubble">
            <div class="message-role">AI Route Assistant</div>
            <p class="message-text muted">Finding routing options…</p>
          </div>
        </div>
      {/if}
    </div>

    <form
      class="chat-input-bar"
      onsubmit={(e) => {
        e.preventDefault();
        sendMessage();
      }}
    >
      <input
        type="text"
        class="chat-input"
        bind:value={input}
        onkeydown={handleKeydown}
        placeholder="Ask about a route (e.g. Best way from NYC to Boston?)"
        aria-label="Ask about a route"
      />
      <button type="submit" class="send-btn" disabled={loading || !input.trim()}>
        Ask AI
      </button>
    </form>
  </div>
</section>

<style>
  .route-finder-page {
    max-width: 960px;
    margin: 0 auto;
    padding: var(--space-lg) var(--space-md) var(--space-2xl);
    display: flex;
    flex-direction: column;
    gap: var(--space-lg);
  }

  .page-header h1 {
    font-size: var(--text-2xl);
    font-weight: 800;
    letter-spacing: var(--tracking-display);
    margin-bottom: var(--space-xs);
  }

  .subtitle {
    color: var(--color-ink-2);
    font-size: var(--text-sm);
  }

  .chips-row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-xs);
  }

  .prompt-chip {
    background-color: var(--color-paper-3);
    color: var(--color-ink);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-pill);
    min-height: 36px;
    padding: var(--space-2xs) var(--space-md);
    font-size: var(--text-xs);
    font-weight: 500;
    cursor: pointer;
    transition: border-color var(--dur-micro) steps(1), background-color var(--dur-micro) steps(1), color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .prompt-chip:hover {
      border-color: var(--color-accent);
      background-color: var(--color-accent-soft);
      color: var(--color-accent);
    }
  }

  .chat-card {
    background-color: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .messages-list {
    padding: var(--space-lg);
    display: flex;
    flex-direction: column;
    gap: var(--space-md);
    max-height: 540px;
    overflow-y: auto;
  }

  .message-row {
    display: flex;
    padding-bottom: var(--space-md);
    border-bottom: var(--rule-hair) solid var(--color-rule);
  }

  .message-row:last-child {
    padding-bottom: 0;
    border-bottom: none;
  }

  .message-row.user {
    justify-content: flex-end;
  }

  .message-row.assistant {
    justify-content: flex-start;
  }

  .message-bubble {
    width: 100%;
  }

  .message-row.user .message-bubble {
    max-width: 80%;
    padding: var(--space-sm) var(--space-md);
    background-color: var(--color-accent-soft);
    border: var(--rule-hair) solid var(--color-accent);
  }

  .message-role {
    font-size: var(--text-xs);
    font-weight: 800;
    color: var(--color-muted);
    margin-bottom: var(--space-2xs);
  }

  .message-text {
    font-size: var(--text-sm);
    color: var(--color-ink);
  }

  .message-text.muted {
    color: var(--color-muted);
  }

  .options-grid {
    margin-top: var(--space-md);
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
    gap: var(--space-sm);
  }

  .option-card {
    background-color: var(--color-paper-2);
    border: var(--rule-hair) solid var(--color-ink-rule);
    border-radius: var(--radius-card);
    padding: var(--space-sm) var(--space-md);
    display: flex;
    flex-direction: column;
    gap: var(--space-xs);
  }

  .option-mode {
    font-weight: 800;
    font-size: var(--text-sm);
    color: var(--color-accent);
  }

  .option-summary {
    font-size: var(--text-xs);
    color: var(--color-ink);
  }

  .option-meta {
    display: flex;
    justify-content: space-between;
    gap: var(--space-xs);
    font-size: var(--text-xs);
    font-variant-numeric: tabular-nums;
    color: var(--color-ink-2);
    margin-top: var(--space-2xs);
    padding-top: var(--space-2xs);
    border-top: var(--rule-hair) solid var(--color-rule);
  }

  .option-cost {
    font-weight: 800;
    color: var(--color-ink);
  }

  .chat-input-bar {
    display: flex;
    gap: var(--space-sm);
    padding: var(--space-md) var(--space-lg);
    border-top: var(--rule-bar) solid var(--color-ink);
    background-color: var(--color-paper-2);
  }

  .chat-input {
    flex: 1;
    min-height: 44px;
    background-color: var(--color-paper-3);
    color: var(--color-ink);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-xs) var(--space-md);
    font-size: var(--text-sm);
    outline: 2px solid transparent;
    outline-offset: -3px;
  }

  .chat-input:focus-visible {
    outline-color: var(--color-focus);
  }

  .send-btn {
    background-color: var(--color-accent);
    color: var(--color-accent-ink);
    border: var(--rule-bar) solid var(--color-accent);
    border-radius: var(--radius-card);
    min-height: 44px;
    padding: var(--space-xs) var(--space-lg);
    font-weight: 800;
    font-size: var(--text-sm);
    white-space: nowrap;
    cursor: pointer;
    transition: background-color var(--dur-micro) steps(1), border-color var(--dur-micro) steps(1);
  }

  @media (hover: hover) {
    .send-btn:hover:not(:disabled) {
      background-color: var(--color-accent-hover);
      border-color: var(--color-accent-hover);
    }
  }

  .send-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  @media (max-width: 640px) {
    .route-finder-page {
      padding: var(--space-md) var(--space-md) var(--space-xl);
      gap: var(--space-md);
    }

    .messages-list {
      padding: var(--space-md);
    }

    .message-row.user .message-bubble {
      max-width: 95%;
    }

    .chat-input-bar {
      padding: var(--space-sm) var(--space-md);
      flex-direction: column;
    }

    .send-btn {
      width: 100%;
    }
  }
</style>
