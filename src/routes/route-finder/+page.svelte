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

  import { reportClientError } from '$lib/telemetry';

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

    // No canned route matched: report to telemetry so fallback usage is observable,
    // and ask the user to rephrase instead of fabricating routing options.
    reportClientError(
      'client.route_finder_unmatched_question',
      `No sample route matched question: "${question.trim().slice(0, 120)}"`,
      'warn'
    );

    return {
      text: 'I can\'t understand your question. Please try asking travel-specific questions like "Best way from NYC to Boston?"',
      options: []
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
  <title>Route Finder — Travel App</title>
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
            <div class="message-role">{msg.role === 'user' ? 'You' : 'Route Assistant'}</div>
            <p class="message-text">{msg.text}</p>

            {#if msg.options && msg.options.length > 0}
              <div class="options-grid sample-options">
                {#each msg.options as opt}
                  <div class="option-card">
                    <div class="option-mode">{opt.mode}</div>
                    <div class="option-summary">{opt.summary}</div>
                    <div class="option-meta">
                      <span>⏱ {opt.duration}</span>
                      <span>💵 {opt.estimatedCost}</span>
                    </div>
                    <span class="sample-badge">Sample data — not live pricing</span>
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
            <div class="message-role">Route Assistant</div>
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
    padding: 1.5rem 1.5rem 3rem;
    display: flex;
    flex-direction: column;
    gap: 1.5rem;
  }

  .page-header h1 {
    font-size: 1.85rem;
    font-weight: 800;
    letter-spacing: -0.02em;
    margin-bottom: 0.35rem;
  }

  .subtitle {
    color: var(--text-muted);
    font-size: 0.95rem;
  }

  .chips-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }

  .prompt-chip {
    background-color: var(--surface);
    color: var(--text);
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0.45rem 0.9rem;
    font-size: 0.85rem;
    cursor: pointer;
    transition: border-color 0.15s ease, background-color 0.15s ease;
  }

  .prompt-chip:hover {
    border-color: var(--brand-primary);
    background-color: var(--brand-primary-soft);
  }

  .chat-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-sm);
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .messages-list {
    padding: 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    max-height: 540px;
    overflow-y: auto;
  }

  .message-row {
    display: flex;
  }

  .message-row.user {
    justify-content: flex-end;
  }

  .message-row.assistant {
    justify-content: flex-start;
  }

  .message-bubble {
    max-width: 85%;
    padding: 0.9rem 1.1rem;
    border-radius: var(--radius-md);
    border: 1px solid var(--border);
    background-color: var(--surface-alt);
  }

  .message-row.user .message-bubble {
    background-color: var(--brand-primary-soft);
    border-color: var(--brand-primary);
  }

  .message-role {
    font-size: 0.75rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-muted);
    margin-bottom: 0.3rem;
  }

  .message-text {
    font-size: 0.95rem;
  }

  .message-text.muted {
    color: var(--text-muted);
  }

  .options-grid {
    margin-top: 0.85rem;
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
    gap: 0.75rem;
  }

  .option-card {
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.85rem 1rem;
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    box-shadow: var(--shadow-sm);
    transition: border-color 0.15s ease, transform 0.15s ease;
  }

  .option-card:hover {
    border-color: var(--border-focus);
    transform: translateY(-1px);
  }

  .option-mode {
    font-weight: 700;
    font-size: 0.9rem;
    color: var(--brand-primary);
  }

  .option-summary {
    font-size: 0.85rem;
    color: var(--text);
  }

  .option-meta {
    display: flex;
    justify-content: space-between;
    gap: 0.5rem;
    font-size: 0.8rem;
    font-variant-numeric: tabular-nums;
    color: var(--text-muted);
    margin-top: 0.25rem;
  }

  .sample-badge {
    display: inline-flex;
    align-items: center;
    align-self: flex-start;
    gap: 0.35rem;
    margin-top: 0.5rem;
    padding: 0.2rem 0.5rem;
    border-radius: 999px;
    border: 1px dashed var(--border);
    background-color: var(--surface);
    color: var(--text-muted);
    font-size: 0.7rem;
    font-weight: 600;
    letter-spacing: 0.02em;
  }

  .chat-input-bar {
    display: flex;
    gap: 0.75rem;
    padding: 1rem 1.25rem;
    border-top: 1px solid var(--border);
    background-color: var(--surface-alt);
  }

  .chat-input {
    flex: 1;
    background-color: var(--bg);
    color: var(--text);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.65rem 0.9rem;
    font-size: 0.95rem;
  }

  .chat-input:focus {
    outline: none;
    border-color: var(--brand-primary);
  }

  .send-btn {
    background-color: var(--brand-cta);
    color: var(--brand-cta-contrast);
    border: none;
    border-radius: var(--radius-sm);
    padding: 0.65rem 1.25rem;
    font-weight: 700;
    font-size: 0.9rem;
    cursor: pointer;
    transition: background-color 0.15s ease;
  }

  .send-btn:hover:not(:disabled) {
    background-color: var(--brand-cta-hover);
  }

  .send-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  @media (max-width: 640px) {
    .route-finder-page {
      padding: 1rem 1rem 2rem;
      gap: 1rem;
    }

    .messages-list {
      padding: 1rem;
    }

    .message-bubble {
      max-width: 95%;
    }

    .chat-input-bar {
      padding: 0.85rem 1rem;
      flex-direction: column;
    }

    .send-btn {
      width: 100%;
    }
  }
</style>
