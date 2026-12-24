<script lang="ts">
  import { onMount } from 'svelte';
  import { Card } from '$lib/components/ui/card';
  import * as Select from '$lib/components/ui/select';
  import { Button } from '$lib/components/ui/button';
  import BandwidthChart from '$lib/components/charts/BandwidthChart.svelte';
  import LatencyChart from '$lib/components/charts/LatencyChart.svelte';
  import Skeleton from '$lib/components/ui/skeleton.svelte';
  import StatCard from '$lib/components/shared/StatCard.svelte';
  import SectionHeader from '$lib/components/shared/SectionHeader.svelte';
  import EmptyState from '$lib/components/shared/EmptyState.svelte';
  import PageTransition from '$lib/components/shared/PageTransition.svelte';
  import { Download, Upload, Gauge, ArrowUpDown, FileDown, FileBraces, Clock, ChartColumn } from '@lucide/svelte';
  import { api } from '$lib/api';
  import { t } from '$lib/i18n';
  import { averageLatency, transferredBytes, formatBytes } from '$lib/utils/format';
  import type { BandwidthPoint, LatencyPoint } from '$lib/types';

  const ranges = $derived([
    { value: '1h', label: $t('history.range.1h') },
    { value: '6h', label: $t('history.range.6h') },
    { value: '24h', label: $t('history.range.24h') },
    { value: '7d', label: $t('history.range.7d') },
  ]);

  let selectedRange = $state('24h');
  let bandwidthData: BandwidthPoint[] = $state([]);
  let latencyData: LatencyPoint[] = $state([]);
  let loading = $state(false);
  let initialLoad = $state(true);

  let avgDownload = $derived(
    bandwidthData.length > 0
      ? bandwidthData.reduce((s, p) => s + p.downloadMbps, 0) / bandwidthData.length
      : 0
  );

  let avgUpload = $derived(
    bandwidthData.length > 0
      ? bandwidthData.reduce((s, p) => s + p.uploadMbps, 0) / bandwidthData.length
      : 0
  );

  // null when every probe timed out (used to be NaN).
  let avgLatency = $derived(averageLatency(latencyData));

  // From real time between samples, not "points × range / count" (which was wrong
  // whenever the monitor had not been running for the whole range).
  let totalTransfer = $derived(transferredBytes(bandwidthData));

  let loadError = $state('');
  let requestId = 0;

  async function fetchHistory(range: string) {
    // Ignore answers to an older request when the range changed meanwhile.
    const id = ++requestId;
    loading = true;
    loadError = '';
    try {
      const data = await api<{ bandwidth?: BandwidthPoint[]; latency?: LatencyPoint[] }>(
        `/api/history?range=${encodeURIComponent(range)}`
      );
      if (id !== requestId) return;
      bandwidthData = data?.bandwidth ?? [];
      latencyData = data?.latency ?? [];
    } catch (e) {
      if (id !== requestId) return;
      bandwidthData = [];
      latencyData = [];
      loadError = e instanceof Error ? e.message : String(e);
    } finally {
      if (id === requestId) {
        loading = false;
        initialLoad = false;
      }
    }
  }

  function exportCSV() {
    const rows = ['timestamp,downloadMbps,uploadMbps,latencyMs'];
    const latMap = new Map(latencyData.map((l) => [l.timestamp, l.ms]));
    for (const bw of bandwidthData) {
      const ms = latMap.get(bw.timestamp);
      // Empty cell for a timeout (-1) or a missing probe.
      const lat = ms === undefined || ms < 0 ? '' : ms;
      rows.push(`${new Date(bw.timestamp).toISOString()},${bw.downloadMbps},${bw.uploadMbps},${lat}`);
    }
    const blob = new Blob([rows.join('\n')], { type: 'text/csv' });
    downloadBlob(blob, `airmedic-history-${selectedRange}.csv`);
  }

  function exportJSON() {
    const payload = { range: selectedRange, bandwidth: bandwidthData, latency: latencyData };
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' });
    downloadBlob(blob, `airmedic-history-${selectedRange}.json`);
  }

  function downloadBlob(blob: Blob, filename: string) {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    // Revoking synchronously can cancel the download in some browsers.
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function onRangeChange(val: string | undefined) {
    if (val) {
      selectedRange = val;
      fetchHistory(val);
    }
  }

  onMount(() => {
    fetchHistory(selectedRange);
  });
</script>

<PageTransition>
  <div class="space-y-3">
    <!-- Header Row -->
    <div class="flex items-center justify-between gap-4 flex-wrap" style="animation: fadeUp 0.4s 0ms both cubic-bezier(0.16,1,0.3,1)">
      <div class="flex items-center gap-3">
        <Clock class="text-muted-foreground opacity-50" size={13} />
        <Select.Root type="single" value={selectedRange} onValueChange={onRangeChange}>
          <Select.Trigger aria-label={$t('history.range')} class="w-[140px] h-8 text-[11px] bg-card border-border text-foreground">
            {ranges.find((r) => r.value === selectedRange)?.label ?? selectedRange}
          </Select.Trigger>
          <Select.Content>
            {#each ranges as range}
              <Select.Item value={range.value} label={range.label} class="text-foreground text-[11px]">
                {range.label}
              </Select.Item>
            {/each}
          </Select.Content>
        </Select.Root>
      </div>
      <div class="flex items-center gap-2">
        <Button variant="outline" size="sm" onclick={exportCSV} disabled={bandwidthData.length === 0} class="h-8 text-[11px] border-border text-muted-foreground hover:text-foreground gap-1.5">
          <FileDown size={12} />
          CSV
        </Button>
        <Button variant="outline" size="sm" onclick={exportJSON} disabled={bandwidthData.length === 0} class="h-8 text-[11px] border-border text-muted-foreground hover:text-foreground gap-1.5">
          <FileBraces size={12} />
          JSON
        </Button>
      </div>
    </div>

    <!-- Stat Cards -->
    {#if initialLoad}
      <div class="grid grid-cols-2 md:grid-cols-4 gap-2.5">
        {#each Array(4) as _, i}
          <Card class="overflow-hidden">
            <div class="px-4 py-3.5 space-y-2">
              <Skeleton class="h-3 w-16" />
              <Skeleton class="h-7 w-20" />
              <Skeleton class="h-2.5 w-10" />
            </div>
          </Card>
        {/each}
      </div>
    {:else}
      <div class="grid grid-cols-2 md:grid-cols-4 gap-2.5">
        <StatCard label={$t('history.avg_download')} value={avgDownload.toFixed(1)} unit="Mbps" color="text-blue-400" icon={Download} delay={60} />
        <StatCard label={$t('history.avg_upload')} value={avgUpload.toFixed(1)} unit="Mbps" color="text-purple-400" icon={Upload} delay={120} />
        <StatCard label={$t('history.avg_latency')} value={avgLatency === null ? '—' : avgLatency.toFixed(1)} unit={avgLatency === null && latencyData.length ? $t('common.timeout') : 'ms'} color="text-green-400" icon={Gauge} delay={180} />
        <StatCard label={$t('history.total_transfer')} value={formatBytes(totalTransfer)} unit={$t('history.estimated')} color="text-foreground" icon={ArrowUpDown} delay={240} />
      </div>
    {/if}

    <!-- Charts -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-2.5">
      <Card style="animation: fadeUp 0.4s 300ms both cubic-bezier(0.16,1,0.3,1)">
        <div class="px-4 pt-3.5 pb-1">
          <SectionHeader icon={ChartColumn} label={$t('dash.bandwidth')} />
        </div>
        <div class="px-4 pb-3 h-[240px]">
          {#if loading || initialLoad}
            <div class="flex flex-col items-center justify-center h-full gap-3">
              <Skeleton class="w-full h-full rounded-lg" />
            </div>
          {:else if bandwidthData.length === 0}
            <EmptyState icon={ChartColumn} title={loadError ? $t('history.load_failed') : $t('history.no_bandwidth')} description={loadError || $t('history.no_data_hint')} />
          {:else}
            <div class="chart-enter">
              <BandwidthChart data={bandwidthData} />
            </div>
          {/if}
        </div>
      </Card>

      <Card style="animation: fadeUp 0.4s 360ms both cubic-bezier(0.16,1,0.3,1)">
        <div class="px-4 pt-3.5 pb-1">
          <SectionHeader icon={Gauge} label={$t('dash.latency')} />
        </div>
        <div class="px-4 pb-3 h-[240px]">
          {#if loading || initialLoad}
            <div class="flex flex-col items-center justify-center h-full gap-3">
              <Skeleton class="w-full h-full rounded-lg" />
            </div>
          {:else if latencyData.length === 0}
            <EmptyState icon={Gauge} title={loadError ? $t('history.load_failed') : $t('history.no_latency')} description={loadError || $t('history.no_data_hint')} />
          {:else}
            <div class="chart-enter">
              <LatencyChart data={latencyData} />
            </div>
          {/if}
        </div>
      </Card>
    </div>
  </div>
</PageTransition>

<style>
  @keyframes fadeUp {
    from { opacity: 0; transform: translateY(8px); }
    to { opacity: 1; transform: translateY(0); }
  }

  .chart-enter {
    animation: chartFade 0.5s cubic-bezier(0.16, 1, 0.3, 1) both;
  }

  @keyframes chartFade {
    from { opacity: 0; }
    to { opacity: 1; }
  }
</style>
