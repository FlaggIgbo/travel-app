<script lang="ts">
  import type { SeatMapSpec } from './types';

  interface Props {
    seatMap: SeatMapSpec;
    seat?: string;
    aeroLopaUrl?: string;
  }

  let { seatMap, seat = '', aeroLopaUrl }: Props = $props();

  const parsedSeat = $derived.by(() => {
    const m = seat.trim().toUpperCase().match(/^(\d{1,2})\s*([A-Z])$/);
    if (!m) return null;
    return { row: Number(m[1]), col: m[2] };
  });

  const seatPositionLabel = $derived.by(() => {
    if (!parsedSeat) return null;
    for (const sec of seatMap.sections) {
      if (parsedSeat.row >= sec.startRow && parsedSeat.row <= sec.endRow) {
        const isLeftEdge = sec.left[0] === parsedSeat.col;
        const isRightEdge = sec.right[sec.right.length - 1] === parsedSeat.col;
        const isAisle =
          sec.left[sec.left.length - 1] === parsedSeat.col ||
          sec.right[0] === parsedSeat.col ||
          (sec.center && (sec.center[0] === parsedSeat.col || sec.center[sec.center.length - 1] === parsedSeat.col));
        const pos = isLeftEdge || isRightEdge ? 'Window' : isAisle ? 'Aisle' : 'Middle';
        const exit = seatMap.exitRows?.includes(parsedSeat.row) ? ', exit row' : '';
        return `${sec.name}, ${pos}${exit}`;
      }
    }
    return null;
  });

  function rowsFor(start: number, end: number): number[] {
    const out: number[] = [];
    for (let r = start; r <= end; r++) out.push(r);
    return out;
  }

  const linkUrl = $derived(aeroLopaUrl || seatMap.aeroLopaUrl);
</script>

<div class="seatmap-panel">
  <div class="seatmap-header">
    <div class="seatmap-title-group">
      <span class="seatmap-title">Aircraft seat map: {seatMap.aircraftName} ({seatMap.aircraftType})</span>
      {#if parsedSeat && seatPositionLabel}
        <span class="seatmap-badge">Seat {parsedSeat.row}{parsedSeat.col} ({seatPositionLabel})</span>
      {:else if seat}
        <span class="seatmap-badge">Seat {seat}</span>
      {/if}
    </div>
    {#if linkUrl}
      <a href={linkUrl} target="_blank" rel="noopener noreferrer" class="aerolopa-link">
        Full AeroLOPA map
      </a>
    {/if}
  </div>

  <div class="seatmap-scroll">
    <div class="cabin-fuselage">
      {#each seatMap.sections as sec}
        <div class="cabin-section">
          <div class="section-label">{sec.name}</div>
          {#each rowsFor(sec.startRow, sec.endRow) as row}
            {@const isExit = seatMap.exitRows?.includes(row)}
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
</div>

<style>
  .seatmap-panel {
    background-color: var(--color-paper-2);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-sm) var(--space-md);
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
  }

  .seatmap-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-xs);
    flex-wrap: wrap;
  }

  .seatmap-title-group {
    display: flex;
    align-items: center;
    gap: var(--space-xs);
    flex-wrap: wrap;
  }

  .seatmap-title {
    font-size: var(--text-sm);
    font-weight: 800;
    color: var(--color-ink);
  }

  .seatmap-badge {
    font-size: var(--text-xs);
    font-weight: 800;
    padding: var(--space-2xs) var(--space-xs);
    border-radius: var(--radius-card);
    border: var(--rule-hair) solid var(--color-accent);
    background-color: var(--color-accent-soft);
    color: var(--color-accent);
  }

  .aerolopa-link {
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-ink);
    text-decoration: underline;
    text-underline-offset: 0.16em;
  }

  @media (hover: hover) {
    .aerolopa-link:hover {
      color: var(--color-accent);
    }
  }

  .seatmap-scroll {
    max-height: 220px;
    overflow-y: auto;
    padding: var(--space-xs);
    background-color: var(--color-paper-3);
    border: var(--rule-hair) solid var(--color-rule);
    border-radius: var(--radius-card);
  }

  .cabin-fuselage {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
    align-items: center;
  }

  .cabin-section {
    display: flex;
    flex-direction: column;
    gap: var(--space-2xs);
    width: 100%;
    max-width: 340px;
  }

  .section-label {
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-muted);
    text-align: center;
    margin-bottom: var(--space-3xs);
  }

  .cabin-row {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2xs);
    padding: var(--space-3xs) var(--space-2xs);
    border-radius: var(--radius-card);
  }

  .cabin-row.exit-row {
    background-color: var(--color-warning-soft);
  }

  .row-num {
    width: 1.5rem;
    font-size: var(--text-xs);
    color: var(--color-muted);
    text-align: right;
    font-variant-numeric: tabular-nums;
  }

  .seat-group {
    display: flex;
    gap: var(--space-3xs);
  }

  .aisle-gap {
    width: 2rem;
    font-size: var(--text-xs);
    font-weight: 800;
    color: var(--color-warning);
    text-align: center;
  }

  .seat-cell {
    width: 1.65rem;
    height: 1.45rem;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: var(--text-xs);
    font-weight: 500;
    border-radius: var(--radius-card);
    border: var(--rule-hair) solid var(--color-rule);
    background-color: var(--color-seat-avail);
    color: var(--color-ink-2);
  }

  .seat-cell.selected {
    background-color: var(--color-accent);
    border-color: var(--color-accent);
    color: var(--color-accent-ink);
    font-weight: 800;
  }
</style>
