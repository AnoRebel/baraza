import type { SharedFile } from "@baraza/types";

/**
 * The picture a listed file is drawn with: where it is, if it has one here, and
 * whether it may be downloaded without being asked for.
 */
export function useFilePicture(props: { file: SharedFile; covered: boolean; roomId?: string }) {
  const mediaUrl = useMediaUrl();
  const previewSource = usePreviewSource();
  const { mayLoad } = useMediaLoading();

  /** Where its picture is, if it has one here. */
  const source = computed(() => {
    const { file } = props;
    if (file.held === false) return "";
    // Covered, what the server sends is already obscured, and an animation has
    // no such version.
    if (props.covered) return previewSource(file, true);
    // An animation has no still preview, so it plays here as in its message.
    return file.animated ? mediaUrl(file.url) : previewSource(file);
  });
  /** What has arrived, which stays whatever becomes of the connection or the setting. */
  const loaded = ref<string>();
  const mayDraw = computed(
    () => loaded.value === source.value || mayLoad(props.roomId, props.file.id),
  );
  const picture = computed(() => (mayDraw.value ? source.value : ""));

  return { source, loaded, mayDraw, picture };
}
