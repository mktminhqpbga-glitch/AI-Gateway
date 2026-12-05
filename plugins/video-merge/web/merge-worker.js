import createFFmpeg from './ffmpeg-core.js';

const protocol = ['-protocol_whitelist', 'file'];
const durationLimit = 600;

function runFFmpeg(core, args) {
  try {
    return core.exec(...args) === 0;
  } finally {
    core.reset();
  }
}

function readClip(core, source, index) {
  let metadata;
  try {
    // This WASM build leaves ffprobe's JS return value unset even on success.
    core.ffprobe('-v', 'error', ...protocol, '-show_format', '-show_streams', '-of', 'json',
      '-o', 'probe.json', source);
    metadata = JSON.parse(core.FS.readFile('probe.json', { encoding: 'utf8' }));
    core.FS.unlink('probe.json');
  } catch {
    throw new Error(`Không đọc được clip ${index + 1}. Hãy kiểm tra tệp video.`);
  } finally {
    core.reset();
  }
  if (!metadata.format) {
    throw new Error(`Không đọc được clip ${index + 1}. Hãy kiểm tra tệp video.`);
  }
  const video = metadata.streams?.find((stream) =>
    stream.codec_type === 'video' && !stream.disposition?.attached_pic);
  const audio = metadata.streams?.find((stream) => stream.codec_type === 'audio');
  const duration = Number(metadata.format?.duration ?? video?.duration);
  if (!video?.width || !video.height || !Number.isFinite(duration) || duration <= 0) {
    throw new Error(`Clip ${index + 1} không có luồng video với thời lượng hợp lệ.`);
  }
  return { video, audio, duration };
}

function frameSize({ width, height, side_data_list }) {
  const rotation = side_data_list?.find((entry) => Number.isFinite(entry.rotation))?.rotation ?? 0;
  if (Math.abs(rotation) % 180 === 90) [width, height] = [height, width];
  const scale = Math.min(1, 1280 / Math.max(width, height));
  return [width, height].map((value) => Math.max(2, Math.floor(value * scale / 2) * 2));
}

function encodeClip(core, clip, source, destination, [width, height]) {
  const inputArgs = [...protocol, '-i', source];
  const audioArgs = clip.audio
    ? ['-map', `0:${clip.audio.index}`, '-af', 'apad']
    : ['-map', '1:a'];
  if (!clip.audio) inputArgs.push('-f', 'lavfi', '-i', 'anullsrc=r=48000:cl=stereo');

  return runFFmpeg(core, [
    '-v', 'error', ...inputArgs, '-map', `0:${clip.video.index}`, ...audioArgs,
    '-vf', `scale=${width}:${height}:force_original_aspect_ratio=decrease:force_divisible_by=2,pad=${width}:${height}:(ow-iw)/2:(oh-ih)/2,setsar=1,fps=30`,
    '-c:v', 'libx264', '-preset', 'ultrafast', '-crf', '23', '-maxrate', '4M', '-bufsize', '8M',
    '-pix_fmt', 'yuv420p', '-video_track_timescale', '30000',
    '-c:a', 'aac', '-ar', '48000', '-ac', '2', '-shortest', destination,
  ]);
}

self.addEventListener('message', async ({ data: clips }) => {
  try {
    const wasmURL = new URL('./ffmpeg-core.wasm', import.meta.url).href;
    const core = await createFFmpeg({
      mainScriptUrlOrBlob: import.meta.url + '#' + btoa(JSON.stringify({ wasmURL })),
    });
    core.setLogger(() => {});
    let size;
    let duration = 0;
    const segments = [];
    for (const [index, file] of clips.entries()) {
      const source = 'input.bin';
      self.postMessage({ stage: 'read', index: index + 1 });
      core.FS.writeFile(source, new Uint8Array(await file.arrayBuffer()), { canOwn: true });
      const clip = readClip(core, source, index);
      duration += clip.duration;
      if (duration > durationLimit) throw new Error('Tổng thời lượng ghép tối đa 10 phút.');
      size ??= frameSize(clip.video);

      self.postMessage({ stage: 'encode', index: index + 1 });
      const destination = `clip-${index}.mp4`;
      if (!encodeClip(core, clip, source, destination, size)) {
        throw new Error(`Không chuyển đổi được clip ${index + 1}.`);
      }
      core.FS.unlink(source);
      segments.push(destination);
    }

    self.postMessage({ stage: 'join' });
    core.FS.writeFile('clips.txt', segments.map((name) => `file '${name}'\n`).join(''));
    if (!runFFmpeg(core, [
      '-v', 'error', ...protocol, '-f', 'concat', '-safe', '1', '-i', 'clips.txt',
      '-c', 'copy', '-movflags', '+faststart', 'output.mp4',
    ])) {
      throw new Error('Không tạo được tệp MP4 từ các clip đã chọn.');
    }
    const bytes = core.FS.readFile('output.mp4');
    self.postMessage({ stage: 'complete', bytes }, [bytes.buffer]);
  } catch (error) {
    const message = error instanceof Error && /^(Không|Clip|Tổng)/.test(error.message)
      ? error.message
      : 'Không xử lý được video. Hãy thử lại với clip ngắn hơn hoặc kiểm tra định dạng.';
    self.postMessage({ stage: 'failed', message });
  }
}, { once: true });
