// Chart.js bundled with the app (it used to come from a CDN, which broke the
// dashboard offline and loaded third-party code into a page showing passwords).
import {
  Chart,
  LineController,
  LineElement,
  PointElement,
  LinearScale,
  TimeScale,
  Filler,
  Tooltip,
} from 'chart.js';
import 'chartjs-adapter-date-fns';

Chart.register(LineController, LineElement, PointElement, LinearScale, TimeScale, Filler, Tooltip);

export { Chart };

/** Pick time-axis formats that still make sense for multi-day ranges. */
export function timeAxis(points: { timestamp: number }[]) {
  const span = points.length > 1 ? points[points.length - 1].timestamp - points[0].timestamp : 0;
  const day = 24 * 60 * 60 * 1000;
  return span > 2 * day
    ? { unit: 'day' as const, displayFormats: { day: 'MMM d', hour: 'MMM d HH:mm' } }
    : span > 6 * 60 * 60 * 1000
      ? { unit: 'hour' as const, displayFormats: { hour: 'HH:mm' } }
      : { unit: 'minute' as const, displayFormats: { minute: 'HH:mm' } };
}
