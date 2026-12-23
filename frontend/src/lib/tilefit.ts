import type { RideStat } from './rides';

// Rekta's wide layout fixes a tile at 150px, so a tile takes the span its figures need at their largest size (48px).
const INNER_ONE = 126;
const INNER_WIDE = 284;
const GAP = 32;

function width({ value, unit, label }: RideStat): number {
	const figure = value.length * 25 + (unit ? 10 + unit.length * 9 : 0);
	return Math.max(figure, (label ?? '').length * 6.5);
}

export type TileSpan = 'one' | 'wide' | 'tall';

export function tileSpan(figures: RideStat[]): TileSpan {
	if (figures.length === 1 && width(figures[0]) <= INNER_ONE) return 'one';
	const row = figures.reduce((sum, f) => sum + width(f), 0) + GAP * (figures.length - 1);
	return row <= INNER_WIDE ? 'wide' : 'tall';
}
