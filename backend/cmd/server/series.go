package main

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed series-pool.json
var seriesPoolJSON []byte

//go:embed series-realism-pool.json
var seriesRealismPoolJSON []byte

//go:embed series-wardrobe.json
var seriesWardrobeJSON []byte

const (
	seriesMaxCount        = 200
	seriesMaxLength       = 1500
	seriesAnimeTarget     = 800
	seriesTriggerMax      = 12
	seriesPresetTriggerID = -1
)

// 档位是 PG 与 NSFW 共用的一组键名，但 NSFW 只有「露」「半」两档：
// 露点要求下不存在包裹档，前端 Open 的 NSFW 档位集合也据此生成。
var (
	seriesLevels = []string{"露", "半", "包"}
	nsfwLevels   = []string{"露", "半"}
)

type seriesOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type seriesFace struct {
	seriesOption
	Variants []string `json:"variants"`
	Eyes     string   `json:"eyes"`
	Hair     string   `json:"hair"`
}

type seriesPersonOption struct {
	seriesOption
	DefaultFaceID string `json:"defaultFaceId,omitempty"`
}

type seriesPerson struct {
	seriesPersonOption
	Text      string `json:"text"`
	Accessory string `json:"accessory"`
}

type seriesBody struct {
	seriesOption
	Variants []string `json:"variants"`
	WaistUp  string   `json:"waistUp"`
}

type seriesFraming struct {
	Text    string `json:"text"`
	WaistUp bool   `json:"waistUp"`
}

type seriesOutfit struct {
	Level   string `json:"level"`
	Name    string `json:"name"`
	Text    string `json:"text"`
	WaistUp string `json:"waistUp"`
}

type seriesOutfitCut struct {
	Full  string `json:"full"`
	Upper string `json:"upper"`
}

type seriesWardrobeRecipe struct {
	Family  string   `json:"family"`
	Shapes  []string `json:"shapes"`
	Colors  []string `json:"colors"`
	Fabrics []string `json:"fabrics"`
	Accents []string `json:"accents"`
}

type seriesWardrobePool struct {
	Families map[string]map[string][]seriesOutfitCut `json:"families"`
	Recipes  map[string]seriesWardrobeRecipe         `json:"recipes"`
}

type seriesWardrobe struct {
	seriesWardrobePool
	NSFW seriesWardrobePool `json:"nsfw"`
}

var loadSeriesWardrobe = sync.OnceValues(func() (seriesWardrobe, error) {
	var wardrobe seriesWardrobe
	err := json.Unmarshal(seriesWardrobeJSON, &wardrobe)
	return wardrobe, err
})

func (wardrobe seriesWardrobe) nsfwRecipe(recipeID string) (seriesWardrobeRecipe, map[string][]seriesOutfitCut) {
	recipe := wardrobe.NSFW.Recipes[recipeID]
	if len(recipe.Shapes) == 0 || len(recipe.Colors) == 0 || len(recipe.Fabrics) == 0 {
		return seriesWardrobeRecipe{}, nil
	}
	// 不再回落到 PG 的 cut：NSFW 套装必须由 NSFW 池自己说清露在哪里，
	// 缺数据就显式失败，免得「选了 NSFW 却出 PG 装扮」。
	return recipe, wardrobe.NSFW.Families[recipe.Family]
}

func (wardrobe seriesWardrobe) outfits(recipeID, level string, nsfw bool) []seriesOutfit {
	recipe := wardrobe.Recipes[recipeID]
	cutsByLevel := wardrobe.Families[recipe.Family]
	if nsfw {
		nsfwRecipe, nsfwCuts := wardrobe.nsfwRecipe(recipeID)
		if len(nsfwRecipe.Shapes) > 0 {
			// 整套切到 NSFW 池，不做逐档回落：指定档位没有数据就该报缺套装。
			recipe, cutsByLevel = nsfwRecipe, nsfwCuts
		}
	}
	var outfits []seriesOutfit
	for _, tier := range seriesLevels {
		if level != "" && level != "random" && level != tier {
			continue
		}
		for _, cut := range cutsByLevel[tier] {
			for _, shape := range recipe.Shapes {
				for _, color := range recipe.Colors {
					article := "a"
					if strings.HasPrefix(color, "a") || strings.HasPrefix(color, "e") ||
						strings.HasPrefix(color, "i") || strings.HasPrefix(color, "o") {
						article = "an"
					}
					for _, fabric := range recipe.Fabrics {
						name := strings.Join([]string{color, fabric, shape}, " ")
						base := article + " " + name
						accent := ""
						if len(recipe.Accents) > 0 {
							accent = ", paired with " + sampleSeriesText(recipe.Accents)
						}
						outfits = append(outfits, seriesOutfit{
							Level: tier, Name: name,
							Text:    base + " with " + cut.Full + accent,
							WaistUp: base + " with " + cut.Upper + accent,
						})
					}
				}
			}
		}
	}
	return outfits
}

type seriesLook struct {
	seriesOption
	Kind         string   `json:"kind"`
	Wardrobe     string   `json:"wardrobe"`
	DefaultScene string   `json:"defaultScene"`
	Scenes       []string `json:"scenes"`
}

type seriesLookOption struct {
	seriesLook
	ClothingLevels     []string `json:"clothingLevels"`
	NSFWClothingLevels []string `json:"nsfwClothingLevels,omitempty"`
}

type seriesSceneOption struct {
	seriesOption
	HasNSFWPoses bool `json:"hasNsfwPoses,omitempty"`
}

type seriesScene struct {
	seriesOption
	Style       string   `json:"style"`
	Setting     string   `json:"setting"`
	Lighting    string   `json:"lighting"`
	Poses       []string `json:"poses"`
	Expressions []string `json:"expressions"`
	VisibleText bool     `json:"visibleText"`
}

type seriesPool struct {
	People        []seriesPerson      `json:"people"`
	Style         string              `json:"style"`
	PresetTrigger string              `json:"presetTrigger"`
	Negative      string              `json:"negative"`
	NSFWNegative  string              `json:"nsfwNegative"`
	NSFWPoses     map[string][]string `json:"nsfwPoses"`
	// NSFWExpressions 与 NSFWPropLines 是 NSFW 专用的整体替换池：表情不跟场景走
	// （场景只是背景板），道具句自带完整语法，避免与套装句拼接出错。
	NSFWExpressions []string            `json:"nsfwExpressions"`
	NSFWPropLines   []string            `json:"nsfwPropLines"`
	Faces           []seriesFace        `json:"faces"`
	Hair            []string            `json:"hair"`
	Eyes            []string            `json:"eyes"`
	Skin            []string            `json:"skin"`
	Bodies          []seriesBody        `json:"bodies"`
	TierLabels      map[string]string   `json:"tierLabels"`
	Accessories     []string            `json:"accessories"`
	Looks           []seriesLook        `json:"looks"`
	Scenes          []seriesScene       `json:"scenes"`
	Lighting        map[string][]string `json:"lighting"`
	Framings        []seriesFraming     `json:"framings"`
	Closers         []string            `json:"closers"`
}

var loadSeriesPool = sync.OnceValues(func() (seriesPool, error) {
	var pool seriesPool
	err := json.Unmarshal(seriesPoolJSON, &pool)
	return pool, err
})

var loadSeriesRealismPool = sync.OnceValues(func() (seriesPool, error) {
	anime, err := loadSeriesPool()
	if err != nil {
		return seriesPool{}, err
	}
	pool := seriesPool{
		People: anime.People, Hair: anime.Hair,
		Eyes: anime.Eyes, Accessories: anime.Accessories,
	}
	if err := json.Unmarshal(seriesRealismPoolJSON, &pool); err != nil {
		return seriesPool{}, err
	}
	for _, face := range anime.Faces {
		if !slices.ContainsFunc(pool.Faces, func(other seriesFace) bool { return other.ID == face.ID }) {
			pool.Faces = append(pool.Faces, face)
		}
	}
	return pool, nil
})

type seriesMode string

func (mode seriesMode) load(w http.ResponseWriter) (seriesPool, bool) {
	var pool seriesPool
	var err error
	switch mode {
	case "", "anime":
		pool, err = loadSeriesPool()
	case "realism":
		pool, err = loadSeriesRealismPool()
	default:
		writeError(w, http.StatusBadRequest, "请选择有效的画风")
		return seriesPool{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取系列词池")
		return seriesPool{}, false
	}
	return pool, true
}

type seriesTrigger struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Text string `json:"text"`
}

type seriesRequest struct {
	Mode          seriesMode `json:"mode"`
	Kind          string     `json:"kind"`
	PersonID      string     `json:"personId"`
	FaceID        string     `json:"faceId"`
	BodyID        string     `json:"bodyId"`
	LookID        string     `json:"lookId"`
	ClothingLevel string     `json:"clothingLevel"`
	NSFW          bool       `json:"nsfw"`
	// PoseSource 决定 NSFW 打开时取哪套姿势：空或 "nsfw" 用专用池，
	// "normal" 退回场景自带姿势池。
	PoseSource string  `json:"poseSource"`
	SceneID    string  `json:"sceneId"`
	Count      int     `json:"count"`
	TriggerIDs []int64 `json:"triggerIds"`
}

// seriesResult 携带「为什么没凑够」的现场数据：前端据此说明瓶颈在组合空间
// 还是长度闸门，而不是笼统地把原因归到字符上限。
type seriesResult struct {
	Entries       []jsonEntry
	Subject       string
	Rounds        int // 单套服装可搭配的拍摄参数组合数
	Outfits       int // 本次展开的套装数
	LengthDropped int // 因超过 seriesMaxLength 被丢弃的条目数
}

func (a *app) seriesOptions(w http.ResponseWriter, r *http.Request) {
	mode := seriesMode(r.URL.Query().Get("mode"))
	primaryMode := mode
	if mode == "random" {
		primaryMode = "anime"
	}
	pool, ok := primaryMode.load(w)
	if !ok {
		return
	}
	wardrobe, err := loadSeriesWardrobe()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取穿搭规则")
		return
	}
	people := make([]seriesPersonOption, 0, len(pool.People))
	for _, person := range pool.People {
		people = append(people, person.seriesPersonOption)
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT id, name, text FROM series_triggers ORDER BY id")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取 LoRA 触发词")
		return
	}
	defer rows.Close()
	triggers := make([]seriesTrigger, 0)
	if pool.PresetTrigger != "" {
		// 内置 LoRA 只属于 Anime 词池；随机画风下也列出来，但标明适用范围，
		// 选中后由 resolve 把落地画风收敛到 anime。
		name := "沙漏 LoRA"
		if mode == "random" {
			name = "沙漏 LoRA（仅 Anime）"
		}
		triggers = append(triggers, seriesTrigger{ID: seriesPresetTriggerID, Name: name, Text: pool.PresetTrigger})
	}
	for rows.Next() {
		var trigger seriesTrigger
		if err := rows.Scan(&trigger.ID, &trigger.Name, &trigger.Text); err != nil {
			writeError(w, http.StatusInternalServerError, "无法读取 LoRA 触发词")
			return
		}
		triggers = append(triggers, trigger)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取 LoRA 触发词")
		return
	}
	faces := []seriesOption{{ID: "random", Label: "随机脸型"}}
	for _, face := range pool.Faces {
		faces = append(faces, face.seriesOption)
	}
	bodies := make([]seriesOption, 0, len(pool.Bodies))
	for _, body := range pool.Bodies {
		bodies = append(bodies, body.seriesOption)
	}
	scope := seriesMode("")
	if mode == "random" {
		scope = primaryMode
	}
	looks, scenes := pool.lookOptions(wardrobe, scope)
	if mode == "random" {
		realism, ok := seriesMode("realism").load(w)
		if !ok {
			return
		}
		realLooks, realScenes := realism.lookOptions(wardrobe, "realism")
		looks = append(looks, realLooks...)
		scenes = append(scenes, realScenes...)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"people": people,
		"faces":  faces, "bodies": bodies, "looks": looks, "scenes": scenes,
		"triggers": triggers, "maxCount": seriesMaxCount, "maxTriggers": seriesTriggerMax,
	})
}

func (pool seriesPool) lookOptions(wardrobe seriesWardrobe, scope seriesMode) ([]seriesLookOption, []seriesSceneOption) {
	scenes := make([]seriesSceneOption, 0, len(pool.Scenes))
	for _, scene := range pool.Scenes {
		scenes = append(scenes, seriesSceneOption{
			seriesOption: scope.option(scene.seriesOption),
			HasNSFWPoses: len(pool.NSFWPoses[scene.ID]) > 0,
		})
	}
	looks := make([]seriesLookOption, 0, len(pool.Looks))
	for _, look := range pool.Looks {
		option := seriesLookOption{seriesLook: look, ClothingLevels: []string{}}
		if scope != "" {
			option.seriesOption = scope.option(look.seriesOption)
			option.DefaultScene = string(scope) + ":" + look.DefaultScene
			option.Scenes = make([]string, 0, len(look.Scenes))
			for _, id := range look.Scenes {
				option.Scenes = append(option.Scenes, string(scope)+":"+id)
			}
		}
		recipe := wardrobe.Recipes[look.Wardrobe]
		_, nsfwCuts := wardrobe.nsfwRecipe(look.Wardrobe)
		for _, level := range seriesLevels {
			if len(wardrobe.Families[recipe.Family][level]) > 0 {
				option.ClothingLevels = append(option.ClothingLevels, level)
			}
			if len(nsfwCuts[level]) > 0 {
				option.NSFWClothingLevels = append(option.NSFWClothingLevels, level)
			}
		}
		looks = append(looks, option)
	}
	return looks, scenes
}

func (mode seriesMode) option(option seriesOption) seriesOption {
	switch mode {
	case "anime":
		option.Label += " · Anime"
	case "realism":
		option.Label += " · 真人"
	default:
		return option
	}
	option.ID = string(mode) + ":" + option.ID
	return option
}

func (a *app) saveSeriesTrigger(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "请输入触发词名称和内容")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Text = strings.TrimSpace(input.Text)
	if input.Name == "" || input.Text == "" || utf8.RuneCountInString(input.Name) > 60 ||
		utf8.RuneCountInString(input.Text) > 240 || strings.ContainsFunc(input.Name+input.Text, unicode.IsControl) {
		writeError(w, http.StatusBadRequest, "名称须为 1–60 字，触发词须为 1–240 字，请使用单行文本")
		return
	}
	trigger := seriesTrigger{Name: input.Name, Text: input.Text}
	err := a.db.QueryRowContext(r.Context(), `
INSERT INTO series_triggers(name, text) VALUES(?, ?)
ON CONFLICT(text) DO UPDATE SET name = excluded.name
RETURNING id`, input.Name, input.Text).Scan(&trigger.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "触发词保存失败")
		return
	}
	writeJSON(w, http.StatusOK, trigger)
}

func (a *app) deleteSeriesTrigger(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的触发词")
		return
	}
	res, err := a.db.ExecContext(r.Context(), "DELETE FROM series_triggers WHERE id = ?", id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "触发词删除失败")
		return
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "触发词删除失败")
		return
	}
	if deleted == 0 {
		writeError(w, http.StatusNotFound, "触发词不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (a *app) previewSeries(w http.ResponseWriter, r *http.Request) {
	var input seriesRequest
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "无效的生成选项")
		return
	}
	if input.Count < 1 || input.Count > seriesMaxCount || len(input.TriggerIDs) > seriesTriggerMax {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("数量须为 1–%d，额外触发词最多选 %d 项", seriesMaxCount, seriesTriggerMax))
		return
	}
	pool, look, scene, ok := input.resolve(w)
	if !ok {
		return
	}
	triggers := make([]string, 0, len(input.TriggerIDs))
	for _, id := range input.TriggerIDs {
		trigger := pool.PresetTrigger
		if id == seriesPresetTriggerID && trigger == "" {
			writeError(w, http.StatusBadRequest, "该画风没有此内置 LoRA 触发词")
			return
		}
		if id != seriesPresetTriggerID {
			err := a.db.QueryRowContext(r.Context(), "SELECT text FROM series_triggers WHERE id = ?", id).Scan(&trigger)
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusBadRequest, "所选 LoRA 触发词不存在")
				return
			}
			if err != nil {
				writeError(w, http.StatusInternalServerError, "无法读取 LoRA 触发词")
				return
			}
		}
		if !slices.Contains(triggers, trigger) {
			triggers = append(triggers, trigger)
		}
	}
	result, err := pool.generate(input, strings.Join(triggers, ", "))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var batchID [6]byte
	if _, err := rand.Read(batchID[:]); err != nil {
		writeError(w, http.StatusInternalServerError, "无法创建批次编号")
		return
	}
	groupPrefix := "moss-" + string(input.Mode) + "-"
	if input.NSFW {
		groupPrefix += "nsfw-"
	}
	group := groupPrefix + input.LookID + "-" + time.Now().UTC().Format("20060102") + "-" + hex.EncodeToString(batchID[:])
	writeJSON(w, http.StatusOK, map[string]any{
		"group": group, "subject": result.Subject, "requested": input.Count, "entries": result.Entries,
		"rounds": result.Rounds, "outfits": result.Outfits, "lengthDropped": result.LengthDropped,
		"selection": map[string]string{"mode": string(input.Mode), "look": look.Label, "scene": scene.Label},
	})
}

func (input *seriesRequest) resolve(w http.ResponseWriter) (seriesPool, seriesLook, seriesScene, bool) {
	fail := func(message string) (seriesPool, seriesLook, seriesScene, bool) {
		writeError(w, http.StatusBadRequest, message)
		return seriesPool{}, seriesLook{}, seriesScene{}, false
	}
	if input.Kind != "" && input.Kind != "random" && input.Kind != "outfit" && input.Kind != "occupation" {
		return fail("请选择有效的穿搭或职业类型")
	}
	mode := input.Mode
	if mode == "" {
		mode = "anime"
	}
	for _, id := range []*string{&input.LookID, &input.SceneID} {
		prefix, value, scoped := strings.Cut(*id, ":")
		if !scoped {
			continue
		}
		if (prefix != "anime" && prefix != "realism") || (mode != "random" && seriesMode(prefix) != mode) {
			return fail("所选穿搭和场景属于不同画风")
		}
		mode, *id = seriesMode(prefix), value
	}
	// 内置 LoRA 触发词只存在于 Anime 词池。画风被前缀锁定成真人时不能硬塞，
	// 否则触发词会污染与它无关的真人提示词。
	if mode == "realism" && slices.Contains(input.TriggerIDs, seriesPresetTriggerID) {
		return fail("内置 LoRA 触发词仅适用于 Anime 画风")
	}
	modes := []seriesMode{mode}
	if mode == "random" {
		if slices.Contains(input.TriggerIDs, seriesPresetTriggerID) {
			modes = []seriesMode{"anime"}
		} else {
			modes = []seriesMode{"anime", "realism"}
			mathrand.Shuffle(len(modes), func(i, j int) { modes[i], modes[j] = modes[j], modes[i] })
		}
	}
	wardrobe, err := loadSeriesWardrobe()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取穿搭规则")
		return seriesPool{}, seriesLook{}, seriesScene{}, false
	}
	for _, candidate := range modes {
		pool, ok := candidate.load(w)
		if !ok {
			return seriesPool{}, seriesLook{}, seriesScene{}, false
		}
		look, scene, ok := pool.chooseLookScene(*input, wardrobe)
		if ok {
			input.Mode, input.LookID, input.SceneID = candidate, look.ID, scene.ID
			return pool, look, scene, true
		}
	}
	return fail("找不到符合所选类型、衣服程度和场景的搭配")
}

func (pool seriesPool) chooseLookScene(input seriesRequest, wardrobe seriesWardrobe) (seriesLook, seriesScene, bool) {
	looks := make([]seriesLook, 0, len(pool.Looks))
	for _, look := range pool.Looks {
		if len(look.Scenes) == 0 ||
			(input.Kind != "" && input.Kind != "random" && look.Kind != input.Kind) ||
			(input.LookID != "random" && look.ID != input.LookID) ||
			(input.SceneID != "random" && !slices.Contains(look.Scenes, input.SceneID)) {
			continue
		}
		level := input.ClothingLevel
		if level != "" && level != "random" {
			recipe := wardrobe.Recipes[look.Wardrobe]
			_, nsfwCuts := wardrobe.nsfwRecipe(look.Wardrobe)
			if len(wardrobe.Families[recipe.Family][level]) == 0 && !(input.NSFW && len(nsfwCuts[level]) > 0) {
				continue
			}
		}
		looks = append(looks, look)
	}
	if len(looks) == 0 {
		return seriesLook{}, seriesScene{}, false
	}
	look := looks[mathrand.IntN(len(looks))]
	sceneID := input.SceneID
	if sceneID == "random" {
		sceneID = sampleSeriesText(look.Scenes)
	}
	for _, scene := range pool.Scenes {
		if scene.ID == sceneID {
			return look, scene, true
		}
	}
	return seriesLook{}, seriesScene{}, false
}

func (pool seriesPool) generate(input seriesRequest, triggers string) (seriesResult, error) {
	personIndex := slices.IndexFunc(pool.People, func(person seriesPerson) bool { return person.ID == input.PersonID })
	if input.PersonID == "" && len(pool.People) > 0 {
		personIndex = 0
	}
	if input.PersonID == "random" && len(pool.People) > 0 {
		personIndex = mathrand.IntN(len(pool.People))
	}
	if personIndex == -1 {
		return seriesResult{}, errors.New("请选择有效的人物")
	}
	person := pool.People[personIndex]
	lookIndex := slices.IndexFunc(pool.Looks, func(look seriesLook) bool { return look.ID == input.LookID })
	sceneIndex := slices.IndexFunc(pool.Scenes, func(scene seriesScene) bool { return scene.ID == input.SceneID })
	bodyIndex := slices.IndexFunc(pool.Bodies, func(body seriesBody) bool { return body.ID == input.BodyID })
	if input.BodyID == "random" && len(pool.Bodies) > 0 {
		bodyIndex = mathrand.IntN(len(pool.Bodies))
	}
	if lookIndex == -1 || sceneIndex == -1 || bodyIndex == -1 {
		return seriesResult{}, errors.New("请选择有效的身材、穿搭或职业和场景")
	}
	look, scene, body := pool.Looks[lookIndex], pool.Scenes[sceneIndex], pool.Bodies[bodyIndex]
	if !slices.Contains(look.Scenes, scene.ID) {
		return seriesResult{}, errors.New("请选择适合该穿搭或职业的场景")
	}
	level := input.ClothingLevel
	if level != "" && level != "random" && pool.TierLabels[level] == "" {
		return seriesResult{}, errors.New("请选择有效的衣服程度")
	}
	// NSFW 只有露、半两档：包裹档在 NSFW 语境下不存在，显式拒绝而不是静默降级。
	if input.NSFW && level != "" && level != "random" && !slices.Contains(nsfwLevels, level) {
		return seriesResult{}, errors.New("NSFW 只支持露与半两档")
	}
	if !input.NSFW && input.PoseSource == "nsfw" {
		return seriesResult{}, errors.New("NSFW 姿势需要先打开 NSFW")
	}
	wardrobe, err := loadSeriesWardrobe()
	if err != nil {
		return seriesResult{}, errors.New("无法读取穿搭规则")
	}
	outfits := wardrobe.outfits(look.Wardrobe, level, input.NSFW)
	if len(outfits) == 0 {
		return seriesResult{}, errors.New("当前穿搭或职业没有这个档位的套装")
	}
	mathrand.Shuffle(len(outfits), func(i, j int) {
		outfits[i], outfits[j] = outfits[j], outfits[i]
	})
	faceID := input.FaceID
	if faceID == "" {
		faceID = person.DefaultFaceID
	}
	faceIndex := slices.IndexFunc(pool.Faces, func(face seriesFace) bool { return face.ID == faceID })
	if (faceID == "" || faceID == "random") && len(pool.Faces) > 0 {
		faceIndex = mathrand.IntN(len(pool.Faces))
	}
	if faceIndex == -1 {
		return seriesResult{}, errors.New("请选择有效的脸型")
	}
	face := pool.Faces[faceIndex]
	if len(face.Variants) == 0 || len(pool.Hair) == 0 || len(pool.Eyes) == 0 || len(pool.Skin) == 0 ||
		len(pool.Accessories) == 0 || len(body.Variants) == 0 {
		return seriesResult{}, errors.New("人物词池缺少外观描述")
	}
	faceText := sampleSeriesText(face.Variants)
	hair, eyes := face.Hair, face.Eyes
	if hair == "" {
		hair = sampleSeriesText(pool.Hair)
	}
	if eyes == "" {
		eyes = sampleSeriesText(pool.Eyes)
	}
	subject := fmt.Sprintf("%s, with %s, %s and %s", person.Text, faceText, eyes, hair)
	if scene.Style != "" {
		subject += ", " + sampleSeriesText(pool.Skin) + ", accented by " + sampleSeriesText(pool.Accessories)
	}
	if person.Accessory != "" {
		subject += ", wearing " + person.Accessory
	}
	subject += "."
	bodyText := sampleSeriesText(body.Variants)
	lights := pool.Lighting[scene.Lighting]
	negative := pool.Negative
	poses := scene.Poses
	if input.NSFW && input.PoseSource != "normal" && len(pool.NSFWPoses[scene.ID]) > 0 {
		poses = pool.NSFWPoses[scene.ID]
	}
	expressions := scene.Expressions
	if input.NSFW && len(pool.NSFWExpressions) > 0 {
		expressions = pool.NSFWExpressions
	}
	propLines := []string(nil)
	if input.NSFW {
		propLines = pool.NSFWPropLines
	}
	if input.NSFW && pool.NSFWNegative != "" {
		negative = pool.NSFWNegative
	}
	if scene.VisibleText {
		tags := strings.Split(negative, ", ")
		tags = slices.DeleteFunc(tags, func(tag string) bool { return tag == "text" })
		negative = strings.Join(tags, ", ")
	}
	poseCount, lightCount := len(poses), len(lights)
	frameCount, expressionCount := len(pool.Framings), len(expressions)
	propCount := len(propLines)
	propFactor := max(propCount, 1)
	closerCount := len(pool.Closers)
	rounds := poseCount * lightCount * frameCount * expressionCount * closerCount * propFactor
	shots := mathrand.Perm(rounds)
	result := seriesResult{Rounds: rounds, Outfits: len(outfits), Entries: make([]jsonEntry, 0, input.Count)}
	seen := make(map[string]bool)
	for round := 0; round < rounds; round++ {
		for index, outfit := range outfits {
			// Spread the shooting choices across the first pass through the wardrobe.
			shot := shots[(round+index)%rounds]
			pose := shot % poseCount
			light := (shot/poseCount + pose) % lightCount
			frame := (shot/(poseCount*lightCount) + pose + light) % frameCount
			expression := (shot/(poseCount*lightCount*frameCount) + pose) % expressionCount
			prop := (shot/(poseCount*lightCount*frameCount*expressionCount) + expression) % propFactor
			closer := (shot/(poseCount*lightCount*frameCount*expressionCount*propFactor) + frame) % closerCount
			shotFraming := pool.Framings[frame]
			bodyForShot := bodyText
			outfitForShot := outfit.Text
			if shotFraming.WaistUp && body.WaistUp != "" {
				bodyForShot = body.WaistUp
			}
			if shotFraming.WaistUp && outfit.WaistUp != "" {
				outfitForShot = outfit.WaistUp
			}
			style := pool.Style
			if scene.Style != "" {
				style = scene.Style
			}
			parts := []string{style, shotFraming.Text, lights[light], subject, bodyForShot,
				"She wears " + outfitForShot + ".", poses[pose], expressions[expression],
				"Set in " + scene.Setting + "."}
			if propCount > 0 {
				parts = append(parts, propLines[prop])
			}
			closing := pool.Closers[closer]
			if triggers != "" {
				closing += " " + triggers
			}
			content := strings.Join(parts, " ")
			positive := content + " " + closing
			if scene.Style == "" && utf8.RuneCountInString(positive) > seriesAnimeTarget {
				// The Anime style and scene already cover rendering and background.
				positive = content
				if triggers != "" {
					positive += " " + triggers
				}
			}
			if seen[positive] {
				continue
			}
			// 长度闸门单独计数：前端据此区分「组合空间用尽」和「被字符上限截掉」，
			// 免得把瓶颈误报成字符串限制。
			if utf8.RuneCountInString(positive) > seriesMaxLength {
				result.LengthDropped++
				continue
			}
			seen[positive] = true
			result.Entries = append(result.Entries, jsonEntry{
				ID: fmt.Sprintf("%03d", len(result.Entries)+1), Title: fmt.Sprintf("%s · %02d", look.Label, len(result.Entries)+1),
				Desc:     strings.Join([]string{outfit.Name, pool.TierLabels[outfit.Level], outfit.Text}, " · "),
				Positive: positive, Negative: negative,
			})
			if len(result.Entries) == input.Count {
				result.Subject = subject
				return result, nil
			}
		}
	}
	result.Subject = subject
	return result, nil
}

func sampleSeriesText(words []string) string {
	return words[mathrand.IntN(len(words))]
}
