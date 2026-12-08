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
        const exit = seatMap.exitRows?.includes(parsedSeat.row) ? ' · Exit Row' : '';
        return `${sec.name} · ${pos}${exit}`;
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
      <span class="seatmap-title">Aircraft Seat Map · {seatMap.aircraftName} ({seatMap.aircraftType})</span>
      {#if parsedSeat && seatPositionLabel}
        <span class="seatmap-badge">Seat {parsedSeat.row}{parsedSeat.col} · {seatPositionLabel}</span>
      {:else if seat}
        <span class="seatmap-badge">Seat {seat}</span>
      {/if}
    </div>
    {#if linkUrl}
      <a href={linkUrl} target="_blank" rel="noopener noreferrer" class="aerolopa-link">
        Full AeroLOPA Map ↗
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
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.75rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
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

  .seatmap-scroll {
    max-height: 220px;
    overflow-y: auto;
    padding: 0.35rem;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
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
    color: #ffffff;
    font-weight: 700;
    box-shadow: 0 0 0 2px var(--brand-primary-soft);
  }
</style>
