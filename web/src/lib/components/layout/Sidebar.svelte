<script lang="ts">
  import { LayoutDashboard, Activity, Wifi, Globe, Monitor, Bell, Languages } from '@lucide/svelte';
  import { info, connected } from '$lib/stores/sse';
  import { now } from '$lib/stores/clock';
  import { t, locale, setLocale, available } from '$lib/i18n';
  import { formatUptime } from '$lib/utils/format';

  const languages = available();

  interface Props {
    currentPage: string;
    onNavigate: (page: string) => void;
  }

  let { currentPage, onNavigate }: Props = $props();

  const navSections = [
    {
      label: 'nav.section.monitor',
      items: [
        { id: 'dashboard', icon: LayoutDashboard },
        { id: 'history', icon: Activity },
      ],
    },
    {
      label: 'nav.section.manage',
      items: [
        { id: 'networks', icon: Wifi },
        { id: 'dns', icon: Globe },
        { id: 'devices', icon: Monitor },
      ],
    },
    {
      label: 'nav.section.settings',
      items: [
        { id: 'alerts', icon: Bell },
      ],
    },
  ];

  let uptime = $derived($info ? formatUptime($info.startedAt, $now) : '--:--:--');
</script>

<aside class="flex flex-col w-[200px] h-screen bg-card/40 backdrop-blur-md border-r border-border shrink-0">
  <!-- Brand -->
  <div class="flex items-center gap-2 px-4 h-12">
    <div class="relative">
      <span class="block w-[7px] h-[7px] rounded-full {$connected ? 'bg-emerald-400' : 'bg-red-400'}"></span>
      {#if $connected}
        <span class="absolute inset-0 w-[7px] h-[7px] rounded-full bg-emerald-400 animate-ping opacity-30"></span>
      {/if}
    </div>
    <span class="text-[13px] font-semibold tracking-[-0.02em]">airmedic</span>
  </div>

  <!-- Nav -->
  <nav class="flex-1 overflow-y-auto px-2 pt-2 space-y-4">
    {#each navSections as section}
      <div>
        <p class="px-2.5 mb-1 text-[9px] font-semibold uppercase tracking-[0.12em] text-muted-foreground/60">
          {$t(section.label)}
        </p>
        <ul class="space-y-px">
          {#each section.items as item}
            {@const active = currentPage === item.id}
            <li>
              <button
                onclick={() => onNavigate(item.id)}
                aria-current={active ? 'page' : undefined}
                class="w-full flex items-center gap-2 px-2.5 py-[6px] rounded-lg text-[12px] font-medium transition-all duration-150
                  {active
                    ? 'bg-accent text-foreground'
                    : 'text-muted-foreground hover:text-foreground/80 hover:bg-accent/40'}"
              >
                <item.icon size={14} strokeWidth={active ? 2 : 1.5} class="transition-all duration-150 {active ? 'opacity-100' : 'opacity-50'}" />
                <span>{$t(`nav.${item.id}`)}</span>
              </button>
            </li>
          {/each}
        </ul>
      </div>
    {/each}
  </nav>

  <!-- Footer -->
  <div class="px-4 py-3 border-t border-border space-y-3">
    <div>
      <p class="text-[9px] text-muted-foreground/50 uppercase tracking-[0.12em] font-medium">{$t('app.uptime')}</p>
      <p class="text-[11px] font-mono tabular-nums text-muted-foreground mt-0.5">{uptime}</p>
    </div>
    <label class="flex items-center gap-1.5 text-muted-foreground">
      <Languages size={12} class="opacity-60" aria-hidden="true" />
      <span class="sr-only">{$t('app.language')}</span>
      <select
        value={$locale}
        onchange={(e) => setLocale((e.currentTarget as HTMLSelectElement).value)}
        aria-label={$t('app.language')}
        class="flex-1 h-6 rounded-md border border-border bg-background px-1.5 text-[11px] text-foreground focus:outline-none focus:ring-1 focus:ring-foreground/40"
      >
        {#each languages as lang}
          <option value={lang.code}>{lang.name}</option>
        {/each}
      </select>
    </label>
  </div>
</aside>
