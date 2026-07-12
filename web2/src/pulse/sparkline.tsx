// Hand-rolled SVG sparkline (VAL-UI-012: no charting library — CSP-clean inline
// SVG only). A tiny line + optional area fill over an array of values. Pure render,
// no state. General enough for W1-UIKIT to promote later.

export function Sparkline({
  values,
  width = 240,
  height = 44,
  stroke = 'var(--sec-2)',
  label,
}: {
  values: number[];
  width?: number;
  height?: number;
  stroke?: string;
  label: string;
}) {
  if (values.length === 0) return null;
  const max = Math.max(...values);
  const min = Math.min(...values);
  const span = max - min || 1;
  const n = values.length;
  const x = (i: number) => (n === 1 ? width / 2 : (i / (n - 1)) * (width - 2) + 1);
  const y = (v: number) => height - 2 - ((v - min) / span) * (height - 4);
  const line = values.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(' ');
  const area = `1,${height - 1} ${line} ${x(n - 1).toFixed(1)},${height - 1}`;
  return (
    <svg class="spark" width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label={label}>
      <polygon points={area} fill={stroke} opacity="0.12" />
      <polyline points={line} fill="none" stroke={stroke} stroke-width="1.5" stroke-linejoin="round" stroke-linecap="round" />
      <circle cx={x(n - 1)} cy={y(values[n - 1])} r="2.2" fill={stroke} />
    </svg>
  );
}
