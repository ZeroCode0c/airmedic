<script lang="ts">
  import { Card } from '$lib/components/ui/card';
  import { Button } from '$lib/components/ui/button';
  import { Badge } from '$lib/components/ui/badge';
  import * as Table from '$lib/components/ui/table';
  import Skeleton from '$lib/components/ui/skeleton.svelte';
  import SectionHeader from '$lib/components/shared/SectionHeader.svelte';
  import EmptyState from '$lib/components/shared/EmptyState.svelte';
  import PageTransition from '$lib/components/shared/PageTransition.svelte';
  import { Monitor, Wifi, Loader, ScanLine, CircleQuestionMark } from '@lucide/svelte';
  import { api } from '$lib/api';
  import { t } from '$lib/i18n';
  import type { NetworkDevice } from '$lib/types';

  let devices: NetworkDevice[] = $state([]);
  let scanning = $state(false);
  let hasScanned = $state(false);
  let scanError = $state('');

  // Vendor color map for badges
  function vendorBadgeClass(type: string): string {
    const v = type?.toLowerCase() ?? '';
    if (v.includes('apple') || v.includes('mac'))    return 'bg-zinc-700 text-zinc-200 border-zinc-600';
    if (v.includes('samsung') || v.includes('android')) return 'bg-blue-900/60 text-blue-300 border-blue-700';
    if (v.includes('intel') || v.includes('windows') || v.includes('pc')) return 'bg-sky-900/60 text-sky-300 border-sky-700';
    if (v.includes('router') || v.includes('gateway') || v.includes('cisco')) return 'bg-orange-900/60 text-orange-300 border-orange-700';
    if (v.includes('raspberry') || v.includes('linux')) return 'bg-red-900/50 text-red-300 border-red-700';
    if (v.includes('google') || v.includes('chromecast')) return 'bg-green-900/50 text-green-300 border-green-700';
    if (v.includes('sony') || /\blg\b/.test(v) || /\btv\b/.test(v)) return 'bg-purple-900/50 text-purple-300 border-purple-700';
    return 'bg-background text-muted-foreground border-border';
  }

  async function scanDevices() {
    scanning = true;
    scanError = '';
    try {
      const data = await api<NetworkDevice[]>('/api/devices');
      devices = Array.isArray(data) ? data : [];
    } catch (e) {
      devices = [];
      scanError = e instanceof Error ? e.message : String(e);
    } finally {
      scanning = false;
      hasScanned = true;
    }
  }
</script>

<PageTransition>
  <div class="space-y-3">
    <!-- Header row -->
    <div class="flex items-center justify-between" style="animation: fadeUp 0.4s 0ms both cubic-bezier(0.16,1,0.3,1)">
      <div class="flex items-center gap-2.5">
        <SectionHeader icon={Monitor} label={$t('devices.title')} />
        {#if hasScanned}
          <Badge
            variant="outline"
            class="text-[9px] px-1.5 py-0 border-border text-muted-foreground font-mono tabular-nums"
          >
            {$t('devices.count', { n: devices.length })}
          </Badge>
        {/if}
      </div>
      <Button
        onclick={scanDevices}
        disabled={scanning}
        variant="default"
        size="sm"
        class="h-8 text-[11px] gap-1.5"
      >
        {#if scanning}
          <Loader size={12} class="animate-spin" />
          {$t('devices.scanning')}
        {:else}
          <ScanLine size={12} />
          {$t('devices.scan')}
        {/if}
      </Button>
    </div>

    <!-- Table / Empty state -->
    <Card style="animation: fadeUp 0.4s 80ms both cubic-bezier(0.16,1,0.3,1)">
      <div class="px-0 pb-0 pt-0">
        <Table.Root>
          <Table.Header>
            <Table.Row class="border-border hover:bg-transparent">
              <Table.Head class="text-muted-foreground text-[10px] uppercase tracking-[0.08em] pl-4">{$t('devices.col.ip')}</Table.Head>
              <Table.Head class="text-muted-foreground text-[10px] uppercase tracking-[0.08em]">{$t('devices.col.mac')}</Table.Head>
              <Table.Head class="text-muted-foreground text-[10px] uppercase tracking-[0.08em]">{$t('devices.col.hostname')}</Table.Head>
              <Table.Head class="text-muted-foreground text-[10px] uppercase tracking-[0.08em] pr-4">{$t('devices.col.vendor')}</Table.Head>
            </Table.Row>
          </Table.Header>
          <Table.Body>
            {#if scanning}
              {#each Array(6) as _, i}
                <Table.Row class="border-border">
                  <Table.Cell class="pl-4"><Skeleton class="h-4 w-24" /></Table.Cell>
                  <Table.Cell><Skeleton class="h-4 w-28" /></Table.Cell>
                  <Table.Cell><Skeleton class="h-4 w-20" /></Table.Cell>
                  <Table.Cell class="pr-4"><Skeleton class="h-5 w-16 rounded-full" /></Table.Cell>
                </Table.Row>
              {/each}
            {:else if !hasScanned}
              <Table.Row class="border-border hover:bg-transparent">
                <Table.Cell colspan={4} class="p-0">
                  <EmptyState icon={Wifi} title={$t('devices.discover')} description={$t('devices.discover_hint')} />
                </Table.Cell>
              </Table.Row>
            {:else if devices.length === 0}
              <Table.Row class="border-border hover:bg-transparent">
                <Table.Cell colspan={4} class="p-0">
                  <EmptyState icon={CircleQuestionMark} title={scanError ? $t('devices.scan_failed') : $t('devices.none')} description={scanError || $t('devices.none_hint')} />
                </Table.Cell>
              </Table.Row>
            {:else}
              {#each devices as device, i (device.ip + device.mac)}
                <Table.Row class="border-border hover:bg-muted/50 transition-colors duration-150 device-row" style="animation: fadeUp 0.3s {i * 30}ms both cubic-bezier(0.16,1,0.3,1)">
                  <Table.Cell class="pl-4 font-mono text-[11px] text-foreground tabular-nums">
                    {device.ip}
                  </Table.Cell>
                  <Table.Cell class="font-mono text-[11px] text-muted-foreground tabular-nums">
                    {device.mac}
                  </Table.Cell>
                  <Table.Cell class="text-[11px] text-foreground">
                    {#if device.hostname}
                      {device.hostname}
                    {:else}
                      <span class="text-muted-foreground">&mdash;</span>
                    {/if}
                  </Table.Cell>
                  <Table.Cell class="pr-4">
                    {#if device.type}
                      <Badge
                        variant="outline"
                        class="text-[9px] px-2 py-0.5 font-medium border {vendorBadgeClass(device.type)}"
                      >
                        {device.type === 'Unknown' ? $t('devices.unknown') : device.type}
                      </Badge>
                    {:else}
                      <span class="text-[11px] text-muted-foreground">&mdash;</span>
                    {/if}
                  </Table.Cell>
                </Table.Row>
              {/each}
            {/if}
          </Table.Body>
        </Table.Root>
      </div>
    </Card>
  </div>
</PageTransition>

<style>
  @keyframes fadeUp {
    from { opacity: 0; transform: translateY(8px); }
    to { opacity: 1; transform: translateY(0); }
  }
</style>
