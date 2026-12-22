package tenantcli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/json"
)

type mediaSettingsKind int

const (
	noMediaSettings mediaSettingsKind = iota
	gptImageSettings
	grokImageSettings
	grokVideoSettings
	museVideoSettings
	veoVideoSettings
)

var (
	gptImageRatios   = []string{"1:1", "3:2", "2:3"}
	gptImageSizes    = []string{"1024x1024", "1536x1024", "1024x1536"}
	imageQualities   = []string{"low", "medium", "high"}
	grokImageRatios  = []string{"1:1", "16:9", "9:16", "4:3", "3:4", "3:2", "2:3", "20:9", "9:20"}
	grokVideoRatios  = []string{"16:9", "9:16", "1:1", "4:3", "3:4", "3:2", "2:3"}
	veoVideoRatios   = []string{"16:9", "9:16"}
	veoVideoSeconds  = []int{4, 6, 8}
	museVideoRatios  = []string{"16:9", "9:16", "1:1"}
	videoResolutions = []string{"480p", "720p", "1080p"}
)

func IsVertexVeoModel(model string) bool {
	switch model {
	case "veo-3.1-generate-001", "veo-3.1-fast-generate-001":
		return true
	default:
		return false
	}
}

func settingsKind(model Model) mediaSettingsKind {
	upstream := strings.ToLower(strings.TrimSpace(model.UpstreamModel))
	upstream = upstream[strings.LastIndexByte(upstream, '/')+1:]
	switch model.Kind {
	case "image":
		switch upstream {
		case "gpt-image-1.5", "gpt-image-2", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
			return gptImageSettings
		case "grok-imagine-image", "grok-imagine-image-quality", "grok-imagine-image-2.0":
			return grokImageSettings
		}
	case "video":
		if model.Provider == "vertex" && IsVertexVeoModel(model.UpstreamModel) {
			return veoVideoSettings
		}
		if model.Provider == "muse-web" && upstream == "muse-web-video" {
			return museVideoSettings
		}
		if model.Provider == "xai" {
			switch upstream {
			case "grok-imagine-video", "grok-imagine-video-1.5", "grok-imagine-video-1.5-lite", "grok-imagine-video-1.5-preview":
				return grokVideoSettings
			}
		}
	}
	return noMediaSettings
}

// The entries describe values callers can send. Muse settings are prompt preferences,
// so expose them as model rules instead of a matrix of guaranteed output combinations.
func tenantMediaModelInfo(model Model) map[string]any {
	switch settingsKind(model) {
	case gptImageSettings:
		return map[string]any{"imageSizes": gptImageSizes, "imageRatios": gptImageRatios,
			"rules": []map[string]any{mediaSelect("quality", "Chất lượng ảnh", imageQualities)}}
	case grokImageSettings:
		return map[string]any{"imageSizes": []string{"1K", "2K"}, "imageRatios": grokImageRatios}
	case grokVideoSettings:
		durations := videoDurations(model)
		if len(durations) != 0 {
			return map[string]any{"durationResolutionMap": []map[string]any{
				{"duration": durations, "resolution": videoResolutions[:2], "ratio": grokVideoRatios},
			}}
		}
	case veoVideoSettings:
		durations := veoDurations(model)
		if len(durations) == 0 {
			return nil
		}
		short := durations
		options := make([]map[string]any, 0, 2)
		if durations[len(durations)-1] == 8 {
			short = durations[:len(durations)-1]
		}
		if len(short) > 0 {
			options = append(options, map[string]any{"duration": short, "resolution": []string{"720p"}, "ratio": veoVideoRatios})
		}
		if len(short) != len(durations) {
			options = append(options, map[string]any{"duration": []int{8}, "resolution": []string{"720p", "1080p"}, "ratio": veoVideoRatios})
		}
		return map[string]any{"durationResolutionMap": options}
	case museVideoSettings:
		seconds := make([]string, 0, 15)
		for _, n := range videoDurations(model) {
			seconds = append(seconds, strconv.Itoa(n))
		}
		return map[string]any{"rules": []map[string]any{
			mediaSelect("museAspectRatio", "Tỷ lệ yêu cầu trong prompt", museVideoRatios),
			mediaSelect("museResolution", "Độ phân giải yêu cầu trong prompt", videoResolutions),
			mediaSelect("museSeconds", "Thời lượng yêu cầu trong prompt (giây)", seconds),
		}}
	}
	return nil
}

func mediaSelect(field, title string, values []string) map[string]any {
	options := []map[string]string{{"label": "Mặc định", "value": ""}}
	for _, value := range values {
		options = append(options, map[string]string{"label": value, "value": value})
	}
	return map[string]any{"type": "select", "field": field, "title": title, "value": "", "options": options}
}

func videoDurations(model Model) []int {
	var values []int
	for n, maxSeconds := 1, videoDurationLimit(model); n <= maxSeconds; n++ {
		values = append(values, n)
	}
	return values
}

func veoDurations(model Model) []int {
	maxSeconds := videoDurationLimit(model)
	for index, seconds := range veoVideoSeconds {
		if seconds > maxSeconds {
			return veoVideoSeconds[:index]
		}
	}
	return veoVideoSeconds
}

func videoDurationLimit(model Model) int {
	if model.PricingUnit == "video_second" && model.MaxUnits < 15 {
		return int(model.MaxUnits)
	}
	return 15
}

func mediaText(payload map[string]json.RawMessage, field string) (string, error) {
	raw := payload[field]
	if len(raw) == 0 || string(raw) == "null" {
		delete(payload, field)
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%w: %s phải là chuỗi", ErrInvalid, field)
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "default" || value == "auto" || value == "" {
		delete(payload, field)
		return "", nil
	}
	return value, nil
}

func setMediaText(payload map[string]json.RawMessage, field, value string) {
	if value != "" {
		payload[field], _ = json.Marshal(value)
	}
}

func mediaAspectRatio(payload map[string]json.RawMessage) (string, error) {
	ratio, err := mediaText(payload, "aspect_ratio")
	switch ratio {
	case "square":
		ratio = "1:1"
	case "landscape":
		ratio = "16:9"
	case "portrait":
		ratio = "9:16"
	}
	return ratio, err
}

func normalizeTenantMediaSettings(model Model, payload map[string]json.RawMessage) error {
	kind := settingsKind(model)
	switch kind {
	case gptImageSettings, grokImageSettings:
		return normalizeImageSettings(payload, kind)
	case grokVideoSettings, museVideoSettings, veoVideoSettings:
		return normalizeVideoSettings(payload, model, kind)
	}
	return nil
}

func normalizeImageSettings(payload map[string]json.RawMessage, kind mediaSettingsKind) error {
	ratio, err := mediaAspectRatio(payload)
	if err != nil {
		return err
	}
	size, err := mediaText(payload, "size")
	if err != nil {
		return err
	}
	resolution, err := mediaText(payload, "resolution")
	if err != nil {
		return err
	}
	if size == "1k" || size == "2k" {
		if resolution != "" && resolution != size {
			return fmt.Errorf("%w: size và resolution yêu cầu hai kích thước khác nhau", ErrInvalid)
		}
		resolution = size
		delete(payload, "size")
		size = ""
	}
	if resolution != "" && resolution != "1k" && resolution != "2k" {
		return fmt.Errorf("%w: độ phân giải ảnh phải là 1K hoặc 2K", ErrInvalid)
	}
	if kind == grokImageSettings {
		if ratio != "" && !slices.Contains(grokImageRatios, ratio) {
			return fmt.Errorf("%w: tỷ lệ ảnh phải thuộc %s", ErrInvalid, strings.Join(grokImageRatios, ", "))
		}
		setMediaText(payload, "aspect_ratio", ratio)
		setMediaText(payload, "resolution", resolution)
		return nil
	}

	quality, err := mediaText(payload, "quality")
	if err != nil {
		return err
	}
	if quality != "" && !slices.Contains(imageQualities, quality) {
		return fmt.Errorf("%w: chất lượng ảnh phải là low, medium hoặc high", ErrInvalid)
	}
	if size == "" && resolution == "2k" {
		return fmt.Errorf("%w: GPT Image cần size cụ thể khi yêu cầu độ phân giải 2K", ErrInvalid)
	}
	if size == "" && ratio != "" {
		index := slices.Index(gptImageRatios, ratio)
		if index == -1 {
			return fmt.Errorf("%w: GPT Image cần size cụ thể cho tỷ lệ %s", ErrInvalid, ratio)
		}
		size = gptImageSizes[index]
	} else if size == "" && resolution == "1k" {
		size = gptImageSizes[0]
	} else if ratio != "" && !matchingMediaRatio(size, ratio) {
		return fmt.Errorf("%w: kích thước ảnh không khớp tỷ lệ khung hình đã chọn", ErrInvalid)
	}
	delete(payload, "aspect_ratio")
	delete(payload, "resolution")
	setMediaText(payload, "size", size)
	setMediaText(payload, "quality", quality)
	return nil
}

func matchingMediaRatio(size, ratio string) bool {
	w, h, sizeOK := strings.Cut(size, "x")
	rw, rh, ratioOK := strings.Cut(ratio, ":")
	width, wErr := strconv.ParseUint(w, 10, 31)
	height, hErr := strconv.ParseUint(h, 10, 31)
	ratioWidth, rwErr := strconv.ParseUint(rw, 10, 31)
	ratioHeight, rhErr := strconv.ParseUint(rh, 10, 31)
	return sizeOK && ratioOK && wErr == nil && hErr == nil && rwErr == nil && rhErr == nil &&
		width > 0 && height > 0 && ratioWidth > 0 && ratioHeight > 0 &&
		width*ratioHeight == height*ratioWidth
}

func normalizeVideoSettings(payload map[string]json.RawMessage, model Model, kind mediaSettingsKind) error {
	ratio, err := mediaAspectRatio(payload)
	if err != nil {
		return err
	}
	ratios := grokVideoRatios
	switch kind {
	case museVideoSettings:
		ratios = museVideoRatios
	case veoVideoSettings:
		ratios = veoVideoRatios
	}
	if ratio != "" && !slices.Contains(ratios, ratio) {
		return fmt.Errorf("%w: tỷ lệ video phải thuộc %s", ErrInvalid, strings.Join(ratios, ", "))
	}
	resolution, err := mediaText(payload, "resolution")
	if err != nil {
		return err
	}
	quality, err := mediaText(payload, "quality")
	if err != nil {
		return err
	}
	if resolution == "" {
		resolution = quality
	} else if quality != "" && resolution != quality {
		return fmt.Errorf("%w: quality và resolution yêu cầu hai độ phân giải khác nhau", ErrInvalid)
	}
	resolutions := videoResolutions
	if kind == veoVideoSettings {
		resolutions = videoResolutions[1:]
	}
	if resolution != "" && !slices.Contains(resolutions, resolution) {
		return fmt.Errorf("%w: độ phân giải video phải thuộc %s", ErrInvalid, strings.Join(resolutions, ", "))
	}
	setMediaText(payload, "aspect_ratio", ratio)
	setMediaText(payload, "resolution", resolution)
	delete(payload, "quality")

	seconds, limit := 0, videoDurationLimit(model)
	for _, field := range []string{"seconds", "duration"} {
		raw := payload[field]
		delete(payload, field)
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		text := string(raw)
		if raw[0] == '"' {
			_ = json.Unmarshal(raw, &text)
		}
		value, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || value < 1 || value > limit {
			return fmt.Errorf("%w: thời lượng video phải là số nguyên từ 1 đến %d giây", ErrInvalid, limit)
		}
		if seconds != 0 && seconds != value {
			return fmt.Errorf("%w: seconds và duration yêu cầu hai thời lượng khác nhau", ErrInvalid)
		}
		seconds = value
	}
	if kind == veoVideoSettings {
		durations := veoDurations(model)
		if len(durations) == 0 {
			return fmt.Errorf("%w: Veo yêu cầu thời lượng tối thiểu 4 giây", ErrInvalid)
		}
		if seconds == 0 {
			seconds = durations[len(durations)-1]
		}
		if !slices.Contains(durations, seconds) {
			return fmt.Errorf("%w: thời lượng Veo phải thuộc %v giây", ErrInvalid, durations)
		}
		if resolution == "1080p" && seconds != 8 {
			return fmt.Errorf("%w: Veo 1080p yêu cầu 8 giây", ErrInvalid)
		}
	}
	if seconds != 0 {
		payload["seconds"] = json.RawMessage(strconv.Itoa(seconds))
	}
	return nil
}
