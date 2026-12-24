import { execa } from 'execa';

/** Run a command without a shell; return trimmed stdout, or '' on any failure. */
export async function run(cmd: string, args: string[] = [], timeoutMs = 10_000): Promise<string> {
  try {
    const { stdout } = await execa(cmd, args, { timeout: timeoutMs, reject: true, stdin: 'ignore' });
    return stdout.trim();
  } catch {
    return '';
  }
}

/** Like run() but throws with the command's stderr, for actions that must report failure. */
export async function runOrThrow(cmd: string, args: string[], timeoutMs = 30_000): Promise<string> {
  try {
    const { stdout } = await execa(cmd, args, { timeout: timeoutMs, stdin: 'ignore' });
    return stdout.trim();
  } catch (err) {
    const e = err as { stderr?: string; shortMessage?: string; message?: string };
    throw new Error((e.stderr || e.shortMessage || e.message || `${cmd} failed`).trim());
  }
}
