<script lang="ts">
  import { Card } from '$lib/components/ui/card';
  import BandwidthChart from '$lib/components/charts/BandwidthChart.svelte';
  import LatencyChart from '$lib/components/charts/LatencyChart.svelte';
  import { bandwidthHistory, latencyHistory, peakDownload, totalRx, totalTx } from '$lib/stores/network';
  import { lastTick, info, alertLog } from '$lib/stores/sse';
  import { latencyColor } from '$lib/utils/colors';
  import { t } from '$lib/i18n';
  import { alertMessage } from '$lib/utils/alerts';
  import { Download, Upload, Gauge, HardDrive, ArrowUpFromLine, Zap, Globe, TriangleAlert } from '@lucide/svelte';

  // Before the first sample arrives show "—", not a misleading 0.
  let hasTick = $derived($lastTick !== null);
  let dl = $derived($lastTick?.bw.downloadMbps ?? 0);
  let ul = $derived($lastTick?.bw.uploadMbps ?? 0);
  let lat = $derived($lastTick?.lat.ms ?? -1);
  let latClass = $derived(hasTick ? latencyColor(lat) : 'text-muted-foreground');
  // The server keeps the log newest-first.
  let alerts = $derived(($alertLog ?? []).slice(0, 5));

  const stats = $derived([
    { label: $t('dash.download'), value: hasTick ? dl.toFixed(1) : '—', unit: 'Mbps', color: 'text-blue-400', icon: Download },
    { label: $t('dash.upload'), value: hasTick ? ul.toFixed(1) : '—', unit: 'Mbps', color: 'text-purple-400', icon: Upload },
    { label: $t('dash.latency'), value: !hasTick || lat < 0 ? '—' : lat.toFixed(0), unit: hasTick && lat < 0 ? $t('common.timeout') : 'ms', color: latClass, icon: Gauge },
    { label: $t('dash.downloaded'), value: $totalRx, unit: $t('dash.total'), color: 'text-foreground', icon: HardDrive },
    { label: $t('dash.uploaded'), value: $totalTx, unit: $t('dash.total'), color: 'text-foreground', icon: ArrowUpFromLine },
    { label: $t('dash.peak'), value: $peakDownload.toFixed(1), unit: 'Mbps', color: 'text-amber-400', icon: Zap },
  ]);

  type InfoRow = { label: string; value: string; badge?: string };
  let infoRows: InfoRow[] = $derived(
    $info
      ? [
          { label: $t('dash.local_ip'), value: $info.localIP || '—' },
          { label: $t('dash.gateway'), value: $info.gateway || '—' },
          ...($info.dns ?? []).map((d, i) => ({ label: $t('dash.dns_n', { n: i + 1 }), value: d.address, badge: d.provider })),
        ]
      : []
  );
</script>

<div class="space-y-3">
  <!-- Stat Cards -->
  <div class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-6 gap-2.5">
    {#each stats as stat, i}
      <Card class="group relative overflow-hidden" style="animation: fadeUp 0.4s {i * 60}ms both cubic-bezier(0.16,1,0.3,1)">
        <div class="px-4 py-3.5">
          <div class="flex items-center justify-between mb-2">
            <span class="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">{stat.label}</span>
            <stat.icon class="{stat.color} opacity-40 group-hover:opacity-70 transition-opacity duration-300" size={12} />
          </div>
          <p class="text-[22px] font-semibold {stat.color} tracking-tight tabular-nums leading-none">{stat.value}</p>
          <p class="text-[10px] text-muted-foreground mt-1 font-medium">{stat.unit}</p>
        </div>
        <!-- Subtle gradient glow on hover -->
        <div class="absolute inset-0 opacity-0 group-hover:opacity-100 transition-opacity duration-500 pointer-events-none"
             style="background: radial-gradient(ellipse at 50% 0%, hsla(217,92%,60%,0.03) 0%, transparent 70%)"></div>
      </Card>
    {/each}
  </div>

  <!-- Bandwidth Chart — full width for better readability -->
  <Card style="animation: fadeUp 0.4s 360ms both cubic-bezier(0.16,1,0.3,1)">
    <div class="px-4 pt-3.5 pb-0 flex items-center justify-between">
      <span class="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">{$t('dash.bandwidth')}</span>
      <div class="flex items-center gap-3 text-[9px] text-muted-foreground/60">
        <span class="flex items-center gap-1"><span class="w-2 h-0.5 rounded bg-blue-400 inline-block"></span> {$t('chart.download')}</span>
        <span class="flex items-center gap-1"><span class="w-2 h-0.5 rounded bg-purple-400 inline-block"></span> {$t('chart.upload')}</span>
      </div>
    </div>
    <div class="px-3 pb-3 h-[280px]">
      <BandwidthChart data={$bandwidthHistory} />
    </div>
  </Card>

  <!-- Latency Chart -->
  <Card style="animation: fadeUp 0.4s 420ms both cubic-bezier(0.16,1,0.3,1)">
    <div class="px-4 pt-3.5 pb-0 flex items-center justify-between">
      <span class="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">{$t('dash.latency')}</span>
      <span class="flex items-center gap-1 text-[9px] text-muted-foreground/60"><span class="w-2 h-0.5 rounded bg-green-400 inline-block"></span> ms</span>
    </div>
    <div class="px-3 pb-3 h-[200px]">
      <LatencyChart data={$latencyHistory} />
    </div>
  </Card>

  <!-- Info Row -->
  <div class="grid grid-cols-1 lg:grid-cols-2 gap-2.5">
    <Card style="animation: fadeUp 0.4s 500ms both cubic-bezier(0.16,1,0.3,1)">
      <div class="px-4 pt-3.5 pb-1">
        <div class="flex items-center gap-1.5">
          <Globe class="text-muted-foreground" size={11} />
          <span class="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">{$t('dash.network')}</span>
        </div>
      </div>
      <div class="px-4 pb-3.5">
        {#if $info}
          <div class="space-y-1.5">
            {#each infoRows as row}
              <div class="flex items-center justify-between py-1">
                <span class="text-[11px] text-muted-foreground">{row.label}</span>
                <div class="flex items-center gap-1.5">
                  <code class="text-[11px] font-mono text-foreground/80">{row.value}</code>
                  {#if row.badge}
                    <span class="text-[9px] font-medium text-muted-foreground bg-secondary px-1.5 py-0.5 rounded-md">{row.badge}</span>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        {:else}
          <p class="text-[11px] text-muted-foreground py-2">{$t('dash.waiting')}</p>
        {/if}
      </div>
    </Card>

    <Card style="animation: fadeUp 0.4s 560ms both cubic-bezier(0.16,1,0.3,1)">
      <div class="px-4 pt-3.5 pb-1">
        <div class="flex items-center gap-1.5">
          <TriangleAlert class="text-muted-foreground" size={11} />
          <span class="text-[10px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">{$t('dash.recent_alerts')}</span>
        </div>
      </div>
      <div class="px-4 pb-3.5">
        {#if alerts.length > 0}
          <div class="space-y-1.5">
            {#each alerts as alert}
              <div class="flex items-start gap-2 py-1">
                <div class="w-1 h-1 rounded-full bg-amber-400 mt-1.5 shrink-0 glow-yellow"></div>
                <div class="flex-1 min-w-0">
                  <p class="text-[11px] truncate text-foreground/80" title={alertMessage($t, alert)}>{alertMessage($t, alert)}</p>
                  <p class="text-[10px] text-muted-foreground">{new Date(alert.timestamp).toLocaleTimeString()}</p>
                </div>
              </div>
            {/each}
          </div>
        {:else}
          <p class="text-[11px] text-muted-foreground py-2">{$t('dash.no_alerts')}</p>
        {/if}
      </div>
    </Card>
  </div>
</div>

<style>
  @keyframes fadeUp {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
    to {
      opacity: 1;
      transform: translateY(0);
    }
  }
</style>
