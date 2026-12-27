<script lang="ts">
  import type { SeatMapItem, SeatMapSpec } from './types';

  interface Props {
    seatMap?: SeatMapSpec | null;
    seat?: string;
    aeroLopaUrl?: string;
    items?: SeatMapItem[];
  }

  let { seatMap = null, seat = '', aeroLopaUrl, items }: Props = $props();

  const slides = $derived.by<SeatMapItem[]>(() => {
    if (items && items.length > 0) return items;
    if (seatMap) return [{ seatMap, seat, aeroLopaUrl }];
    return [];
  });

  let activeIndex = $state(0);
  let trackEl = $state<HTMLDivElement | null>(null);
  let scrollRaf: number | null = null;

  const safeIndex = $derived(
    slides.length === 0 ? 0 : Math.min(Math.max(activeIndex, 0), slides.length - 1),
  );
  const activeSlide = $derived(slides[safeIndex] ?? null);
  const activeMap = $derived(activeSlide?.seatMap ?? null);
  const activeSeat = $derived(activeSlide?.seat ?? '');
  const activeLinkUrl = $derived(activeSlide?.aeroLopaUrl || activeMap?.aeroLopaUrl);
  const isMulti = $derived(slides.length > 1);

  function parseSeat(raw: string): { row: number; col: string } | null {
    const trimmed = raw.trim().toUpperCase();
    // Matches "12A", "03F", "Car 3, Seat 12B", "Seat 08A"
    const m = trimmed.match(/(?:^|SEAT\s+)0*(\d{1,2})\s*([A-Z])$/);
    if (!m) return null;
    return { row: Number(m[1]), col: m[2] };
  }

  function seatPositionLabelFor(spec: SeatMapSpec | null | undefined, rawSeat: string): string | null {
    if (!spec) return null;
    const parsed = parseSeat(rawSeat);
    if (!parsed) return null;
    for (const sec of spec.sections) {
      if (parsed.row >= sec.startRow && parsed.row <= sec.endRow) {
        const allCols = [...sec.left, ...(sec.center ?? []), ...sec.right];
        if (!allCols.includes(parsed.col)) return null;
        const isLeftEdge = sec.left[0] === parsed.col;
        const isRightEdge = sec.right[sec.right.length - 1] === parsed.col;
        const isAisle =
          sec.left[sec.left.length - 1] === parsed.col ||
          sec.right[0] === parsed.col ||
          (sec.center &&
            (sec.center[0] === parsed.col || sec.center[sec.center.length - 1] === parsed.col));
        const pos = isLeftEdge || isRightEdge ? 'Window' : isAisle ? 'Aisle' : 'Middle';
        const exit = spec.exitRows?.includes(parsed.row) ? ' · Exit Row' : '';
        return `${sec.name} · ${pos}${exit}`;
      }
    }
    return null;
  }

  function mapHeading(spec: SeatMapSpec | null | undefined, carrier?: string): string {
    if (!spec) return carrier ? `${carrier} Seat Map` : 'Seat Map';
    const prefix =
      spec.kind === 'train'
        ? 'Train Seat Map'
        : spec.kind === 'bus'
          ? 'Bus Seat Map'
          : 'Aircraft Seat Map';
    const code = spec.aircraftType ? ` (${spec.aircraftType})` : '';
    return `${prefix} · ${spec.aircraftName}${code}`;
  }

  function rowsFor(start: number, end: number): number[] {
    const out: number[] = [];
    for (let r = start; r <= end; r++) out.push(r);
    return out;
  }

  function selectSlide(idx: number) {
    if (slides.length === 0) return;
    const clamped = Math.min(Math.max(idx, 0), slides.length - 1);
    activeIndex = clamped;
    if (!trackEl) return;
    const target = trackEl.children.item(clamped) as HTMLElement | null;
    if (target) {
      target.scrollIntoView({ behavior: 'smooth', block: 'nearest', inline: 'start' });
    }
  }

  function handleTrackScroll() {
    if (!trackEl || slides.length <= 1) return;
    if (scrollRaf !== null) cancelAnimationFrame(scrollRaf);
    scrollRaf = requestAnimationFrame(() => {
      scrollRaf = null;
      if (!trackEl) return;
      const trackLeft = trackEl.scrollLeft;
      let bestIdx = 0;
      let bestDist = Infinity;
      for (let i = 0; i < trackEl.children.length; i++) {
        const child = trackEl.children.item(i) as HTMLElement;
        const dist = Math.abs(child.offsetLeft - trackEl.offsetLeft - trackLeft);
        if (dist < bestDist) {
          bestDist = dist;
          bestIdx = i;
        }
      }
      if (bestIdx !== activeIndex) {
        activeIndex = bestIdx;
      }
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!isMulti) return;
    if (e.key === 'ArrowLeft' && safeIndex > 0) {
      e.preventDefault();
      selectSlide(safeIndex - 1);
    } else if (e.key === 'ArrowRight' && safeIndex < slides.length - 1) {
      e.preventDefault();
      selectSlide(safeIndex + 1);
    }
  }
</script>

{#if activeSlide}
  {@const activeParsed = parseSeat(activeSeat)}
  {@const activePosition = seatPositionLabelFor(activeMap, activeSeat)}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <div
    class="seatmap-panel"
    role={isMulti ? 'region' : undefined}
    aria-roledescription={isMulti ? 'carousel' : undefined}
    aria-label={isMulti ? 'Reservation seat maps' : undefined}
    tabindex={isMulti ? 0 : undefined}
    onkeydown={handleKeydown}
  >
    <div class="seatmap-header">
      <div class="seatmap-title-group">
        <span class="seatmap-title">{mapHeading(activeMap, activeSlide.carrier)}</span>
        {#if activeParsed && activePosition}
          <span class="seatmap-badge">Seat {activeParsed.row}{activeParsed.col} · {activePosition}</span>
        {:else if activeSeat}
          <span class="seatmap-badge">Seat {activeSeat}</span>
        {/if}
      </div>
      {#if activeLinkUrl}
        <a href={activeLinkUrl} target="_blank" rel="noopener noreferrer" class="aerolopa-link">
          Full AeroLOPA Map ↗
        </a>
      {/if}
    </div>

    {#if isMulti}
      <div class="seatmap-carousel-nav">
        <div class="seatmap-tabs" role="tablist" aria-label="Reservation legs">
          {#each slides as slide, idx (slide.id ?? idx)}
            <button
              type="button"
              role="tab"
              aria-selected={idx === safeIndex}
              class="seatmap-tab"
              class:active={idx === safeIndex}
              onclick={() => selectSlide(idx)}
            >
              <span class="tab-label">{slide.label || `Leg ${idx + 1}`}</span>
              {#if slide.vehicle}
                <span class="tab-vehicle">{slide.vehicle}</span>
              {/if}
              {#if slide.route}
                <span class="tab-route">{slide.route}</span>
              {/if}
              {#if slide.seatMap?.aircraftType}
                <span class="tab-code">{slide.seatMap.aircraftType}</span>
              {/if}
            </button>
          {/each}
        </div>
        <div class="seatmap-arrows">
          <button
            type="button"
            class="carousel-btn"
            aria-label="Previous leg seat map"
            disabled={safeIndex === 0}
            onclick={() => selectSlide(safeIndex - 1)}
          >
            ‹
          </button>
          <span class="carousel-counter">{safeIndex + 1} / {slides.length}</span>
          <button
            type="button"
            class="carousel-btn"
            aria-label="Next leg seat map"
            disabled={safeIndex === slides.length - 1}
            onclick={() => selectSlide(safeIndex + 1)}
          >
            ›
          </button>
        </div>
      </div>
    {/if}

    <div
      class="seatmap-track"
      class:multi={isMulti}
      bind:this={trackEl}
      onscroll={handleTrackScroll}
    >
      {#each slides as slide, idx (slide.id ?? idx)}
        {@const spec = slide.seatMap}
        {@const parsedSeat = parseSeat(slide.seat ?? '')}
        {@const slideLink = slide.aeroLopaUrl || spec?.aeroLopaUrl}
        <div
          class="seatmap-slide"
          aria-hidden={isMulti && idx !== safeIndex}
        >
          {#if spec}
            <div class="seatmap-scroll">
              <div class="cabin-fuselage">
                {#each spec.sections as sec}
                  <div class="cabin-section">
                    <div class="section-label">{sec.name}</div>
                    {#each rowsFor(sec.startRow, sec.endRow) as row}
                      {@const isExit = spec.exitRows?.includes(row)}
                      <div class="cabin-row" class:exit-row={isExit}>
                        <span class="row-num">{row}</span>
                        <div class="seat-group">
                          {#each sec.left as col}
                            {@const active = parsedSeat?.row === row && parsedSeat?.col === col}
                            <span class="seat-cell" class:selected={active} title="Seat {row}{col}">
                              {active ? `${row}${col}` : col}
                            </span>
                          {/each}
                        </div>
                        <span class="aisle-gap">{isExit ? 'EXIT' : ''}</span>
                        {#if sec.center && sec.center.length > 0}
                          <div class="seat-group">
                            {#each sec.center as col}
                              {@const active = parsedSeat?.row === row && parsedSeat?.col === col}
                              <span class="seat-cell" class:selected={active} title="Seat {row}{col}">
                                {active ? `${row}${col}` : col}
                              </span>
                            {/each}
                          </div>
                          <span class="aisle-gap"></span>
                        {/if}
                        <div class="seat-group">
                          {#each sec.right as col}
                            {@const active = parsedSeat?.row === row && parsedSeat?.col === col}
                            <span class="seat-cell" class:selected={active} title="Seat {row}{col}">
                              {active ? `${row}${col}` : col}
                            </span>
                          {/each}
                        </div>
                      </div>
                    {/each}
                  </div>
                {/each}
              </div>
            </div>
          {:else}
            <div class="seatmap-empty">
              <span>No cabin layout available for {slide.vehicle || slide.route || `Leg ${idx + 1}`}.</span>
              {#if slideLink}
                <a href={slideLink} target="_blank" rel="noopener noreferrer" class="aerolopa-link">
                  View Seat Maps on AeroLOPA ↗
                </a>
              {/if}
            </div>
          {/if}
        </div>
      {/each}
    </div>
  </div>
{/if}

<style>
  .seatmap-panel {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.75rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    min-width: 0;
  }

  .seatmap-panel:focus-visible {
    outline: 2px solid var(--brand-primary);
    outline-offset: 2px;
  }

  .seatmap-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .seatmap-title-group {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .seatmap-title {
    font-size: 0.8rem;
    font-weight: 700;
    color: var(--text);
  }

  .seatmap-badge {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 0.15rem 0.55rem;
    border-radius: 999px;
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
  }

  .aerolopa-link {
    font-size: 0.78rem;
    font-weight: 600;
    color: var(--brand-primary);
    text-decoration: none;
  }

  .aerolopa-link:hover {
    text-decoration: underline;
  }

  .seatmap-carousel-nav {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .seatmap-tabs {
    display: flex;
    align-items: center;
    gap: 0.35rem;
    overflow-x: auto;
    min-width: 0;
    flex: 1 1 auto;
    padding-bottom: 2px;
    scrollbar-width: thin;
  }

  .seatmap-tab {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    padding: 0.28rem 0.55rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background-color: var(--surface);
    color: var(--text-muted);
    font-size: 0.72rem;
    font-weight: 600;
    cursor: pointer;
    white-space: nowrap;
    transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
  }

  .seatmap-tab:hover {
    border-color: var(--brand-primary);
    color: var(--text);
  }

  .seatmap-tab.active {
    background-color: var(--brand-primary-soft);
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .tab-label {
    font-weight: 700;
  }

  .tab-vehicle {
    color: var(--text);
  }

  .seatmap-tab.active .tab-vehicle {
    color: var(--brand-primary);
  }

  .tab-code {
    font-size: 0.64rem;
    font-weight: 700;
    padding: 0.05rem 0.3rem;
    border-radius: 4px;
    background-color: var(--surface-alt);
    color: var(--text-muted);
  }

  .seatmap-tab.active .tab-code {
    background-color: var(--surface);
    color: var(--brand-primary);
  }

  .seatmap-arrows {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    flex-shrink: 0;
  }

  .carousel-btn {
    width: 1.6rem;
    height: 1.6rem;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: 999px;
    border: 1px solid var(--border);
    background-color: var(--surface);
    color: var(--text);
    font-size: 1rem;
    line-height: 1;
    cursor: pointer;
  }

  .carousel-btn:hover:not(:disabled) {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .carousel-btn:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }

  .carousel-counter {
    font-size: 0.72rem;
    font-weight: 600;
    color: var(--text-muted);
    font-variant-numeric: tabular-nums;
    min-width: 2.3rem;
    text-align: center;
  }

  .seatmap-track {
    display: flex;
    width: 100%;
    min-width: 0;
  }

  .seatmap-track.multi {
    overflow-x: auto;
    scroll-snap-type: x mandatory;
    scroll-behavior: smooth;
    -webkit-overflow-scrolling: touch;
    touch-action: pan-x pan-y;
    gap: 0.75rem;
    scrollbar-width: thin;
  }

  .seatmap-slide {
    flex: 0 0 100%;
    min-width: 0;
    scroll-snap-align: start;
    scroll-snap-stop: always;
  }

  .seatmap-scroll {
    max-height: 220px;
    overflow-y: auto;
    padding: 0.35rem;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }

  .seatmap-empty {
    min-height: 88px;
    padding: 1rem;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.4rem;
    font-size: 0.78rem;
    color: var(--text-muted);
    background-color: var(--surface);
    border: 1px dashed var(--border);
    border-radius: var(--radius-sm);
    text-align: center;
  }

  .cabin-fuselage {
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
    align-items: center;
  }

  .cabin-section {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    width: 100%;
    max-width: 340px;
  }

  .section-label {
    font-size: 0.68rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-muted);
    text-align: center;
    margin-bottom: 0.1rem;
  }

  .cabin-row {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.35rem;
    padding: 0.1rem 0.25rem;
    border-radius: 4px;
  }

  .cabin-row.exit-row {
    background-color: rgba(251, 188, 4, 0.12);
  }

  .row-num {
    width: 1.4rem;
    font-size: 0.7rem;
    color: var(--text-muted);
    text-align: right;
    font-variant-numeric: tabular-nums;
  }

  .seat-group {
    display: flex;
    gap: 0.2rem;
  }

  .aisle-gap {
    width: 1.8rem;
    font-size: 0.58rem;
    font-weight: 700;
    color: var(--warning);
    text-align: center;
  }

  .seat-cell {
    width: 1.55rem;
    height: 1.35rem;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 0.66rem;
    font-weight: 600;
    border-radius: 4px;
    border: 1px solid var(--border);
    background-color: var(--surface-alt);
    color: var(--text-muted);
  }

  .seat-cell.selected {
    background-color: var(--brand-primary);
    border-color: var(--brand-primary);
    color: var(--brand-primary-contrast);
    font-weight: 700;
    box-shadow: 0 0 0 2px var(--brand-primary-soft);
  }
</style>
