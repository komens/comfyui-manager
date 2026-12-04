package main

import (
	"strings"
	"testing"
)

// NSFW 词池覆盖率与产物校验：每个场景都要有专用姿势，每套穿搭都要有露/半两档的
// NSFW 配方，且产物必须真的切到 NSFW 分支（套装、姿势、表情、道具、负向全都换掉）。

// seriesExposureWords 是「这一档确实露了」的判定词：套装文本必须命中至少一个。
var seriesExposureWords = []string{"nipple", "vulva"}

func seriesTestPools(t *testing.T) map[string]seriesPool {
	t.Helper()
	pools := map[string]seriesPool{}
	anime, err := loadSeriesPool()
	if err != nil {
		t.Fatalf("读取 anime 池失败: %v", err)
	}
	pools["anime"] = anime
	realism, err := loadSeriesRealismPool()
	if err != nil {
		t.Fatalf("读取 realism 池失败: %v", err)
	}
	pools["realism"] = realism
	return pools
}

func TestSeriesNSFWPoseCoverage(t *testing.T) {
	for mode, pool := range seriesTestPools(t) {
		if strings.TrimSpace(pool.NSFWNegative) == "" {
			t.Errorf("%s 池缺 nsfwNegative", mode)
		}
		for _, tag := range []string{"malformed genitals", "mutated nipples", "censored"} {
			if !strings.Contains(pool.NSFWNegative, tag) {
				t.Errorf("%s 池 nsfwNegative 缺 %q", mode, tag)
			}
		}
		if len(pool.NSFWExpressions) < 6 {
			t.Errorf("%s 池 NSFW 表情只有 %d 条", mode, len(pool.NSFWExpressions))
		}
		if len(pool.NSFWPropLines) < 20 {
			t.Errorf("%s 池 NSFW 道具句只有 %d 条", mode, len(pool.NSFWPropLines))
		}
		// 道具池必须同时覆盖假阳具（含尺寸分级）与蔬果异物，否则等于退化回塞子。
		var dildo, veg int
		for _, line := range pool.NSFWPropLines {
			if strings.Contains(line, "dildo") {
				dildo++
			}
			for _, word := range []string{"cucumber", "eggplant", "zucchini", "carrot"} {
				if strings.Contains(line, word) {
					veg++
					break
				}
			}
		}
		if dildo < 6 {
			t.Errorf("%s 池假阳具句只有 %d 条", mode, dildo)
		}
		if veg < 6 {
			t.Errorf("%s 池蔬果异物句只有 %d 条", mode, veg)
		}
		for _, line := range pool.NSFWPropLines {
			if len([]rune(line)) < 30 || !strings.HasSuffix(line, ".") {
				t.Errorf("%s 池道具句不完整: %q", mode, line)
			}
		}
		for _, scene := range pool.Scenes {
			poses := pool.NSFWPoses[scene.ID]
			if len(poses) < 3 {
				t.Errorf("%s 池场景 %s 的 NSFW 姿势只有 %d 条", mode, scene.ID, len(poses))
				continue
			}
			seen := map[string]bool{}
			for _, pose := range poses {
				if len([]rune(pose)) < 20 || !strings.HasSuffix(pose, ".") {
					t.Errorf("%s 池场景 %s 姿势不完整: %q", mode, scene.ID, pose)
				}
				if seen[pose] {
					t.Errorf("%s 池场景 %s 姿势重复: %q", mode, scene.ID, pose)
				}
				seen[pose] = true
			}
		}
	}
}

// seriesTestBody 去掉随机配饰尾巴，只留「款式 + 剪裁」，避免配饰随机导致比对失败。
func seriesTestBody(text string) string {
	if index := strings.Index(text, ", paired with "); index != -1 {
		return text[:index]
	}
	return text
}

func TestSeriesNSFWRecipeCoverage(t *testing.T) {
	wardrobe, err := loadSeriesWardrobe()
	if err != nil {
		t.Fatalf("读取穿搭规则失败: %v", err)
	}
	if len(wardrobe.NSFW.Families) == 0 || len(wardrobe.NSFW.Recipes) == 0 {
		t.Fatalf("nsfw 衣柜为空: %d families / %d recipes",
			len(wardrobe.NSFW.Families), len(wardrobe.NSFW.Recipes))
	}
	for id, recipe := range wardrobe.Recipes {
		nsfw, cuts := wardrobe.nsfwRecipe(id)
		if len(nsfw.Shapes) == 0 || len(nsfw.Colors) == 0 || len(nsfw.Fabrics) == 0 {
			t.Errorf("配方 %s 缺 NSFW 形制/颜色/面料", id)
			continue
		}
		if nsfw.Family != recipe.Family {
			t.Errorf("配方 %s 的 NSFW family 不一致: %s / %s", id, nsfw.Family, recipe.Family)
		}
		// NSFW 只有露与半：包裹档在这里不成立，池子也不该给。
		for _, tier := range nsfwLevels {
			if len(cuts[tier]) == 0 {
				t.Errorf("配方 %s 的 %s family 缺 %s 档 cut", id, recipe.Family, tier)
			}
		}
		if len(cuts["包"]) > 0 {
			t.Errorf("配方 %s 的 NSFW 池仍有包裹档 cut", id)
		}
	}

	for mode, pool := range seriesTestPools(t) {
		for _, look := range pool.Looks {
			if len(wardrobe.Recipes[look.Wardrobe].Shapes) == 0 {
				t.Errorf("%s 池穿搭 %s 引用了不存在的配方 %s", mode, look.ID, look.Wardrobe)
				continue
			}
			if got := len(wardrobe.outfits(look.Wardrobe, "包", true)); got > 0 {
				t.Errorf("%s 池穿搭 %s 在 NSFW 下仍生成了包裹档套装", mode, look.ID)
			}
			for _, tier := range nsfwLevels {
				nsfwOut := wardrobe.outfits(look.Wardrobe, tier, true)
				pgOut := wardrobe.outfits(look.Wardrobe, tier, false)
				if len(nsfwOut) == 0 {
					t.Errorf("%s 池穿搭 %s 的 %s 档没有 NSFW 套装", mode, look.ID, tier)
					continue
				}
				pgText := map[string]bool{}
				for _, outfit := range pgOut {
					pgText[outfit.Text] = true
				}
				for _, outfit := range nsfwOut {
					if pgText[outfit.Text] {
						t.Errorf("%s 池穿搭 %s 的 NSFW 套装与 PG 相同: %q", mode, look.ID, outfit.Text)
						break
					}
					for _, text := range []string{outfit.Text, outfit.WaistUp} {
						if strings.Contains(text, "with with") || strings.Contains(text, "  ") ||
							!strings.Contains(text, " with ") {
							t.Errorf("%s 池穿搭 %s 套装拼接异常: %q", mode, look.ID, text)
							continue
						}
						exposed := false
						for _, word := range seriesExposureWords {
							if strings.Contains(text, word) {
								exposed = true
								break
							}
						}
						if !exposed {
							t.Errorf("%s 池穿搭 %s 的 %s 档没写清露点: %q", mode, look.ID, tier, text)
						}
						// 形制/面料/剪裁是三个独立随机位，拼接后不许出现同词硬重复
						// （"lace lace bra"）或材质撞车（"fishnet" 形制 + 渔网面料）。
						body := strings.TrimSpace(strings.Split(text, ", paired with ")[0])
						if word := seriesTestDupWord(body); word != "" {
							t.Errorf("%s 池穿搭 %s 套装叠词 %q: %q", mode, look.ID, word, text)
						}
						if material := seriesTestMaterialDup(body); material != "" {
							t.Errorf("%s 池穿搭 %s 套装材质重复 %q: %q", mode, look.ID, material, text)
						}
					}
				}
			}
		}
	}
}

func TestSeriesNSFWGenerate(t *testing.T) {
	for mode, pool := range seriesTestPools(t) {
		wardrobe, err := loadSeriesWardrobe()
		if err != nil {
			t.Fatalf("读取穿搭规则失败: %v", err)
		}
		if len(pool.Looks) == 0 || len(pool.Bodies) == 0 {
			t.Fatalf("%s 池缺穿搭或身材", mode)
		}
		for _, look := range pool.Looks {
			sceneIndex := -1
			for i, scene := range pool.Scenes {
				if scene.ID == look.Scenes[0] {
					sceneIndex = i
					break
				}
			}
			if sceneIndex == -1 {
				t.Fatalf("%s 池穿搭 %s 的场景 %s 不存在", mode, look.ID, look.Scenes[0])
			}
			scene := pool.Scenes[sceneIndex]
			input := seriesRequest{
				Kind: look.Kind, LookID: look.ID, SceneID: scene.ID,
				BodyID: pool.Bodies[0].ID, FaceID: "random",
				ClothingLevel: "露", NSFW: true, Count: 3,
			}
			result, err := pool.generate(input, "")
			if err != nil {
				t.Errorf("%s 池穿搭 %s 生成失败: %v", mode, look.ID, err)
				continue
			}
			if len(result.Entries) == 0 {
				t.Errorf("%s 池穿搭 %s NSFW 生成无条目", mode, look.ID)
				continue
			}
			nsfwOnly := wardrobe.outfits(look.Wardrobe, "露", true)
			for _, entry := range result.Entries {
				if !scene.VisibleText && !strings.Contains(entry.Negative, "malformed genitals") {
					t.Errorf("%s 池场景 %s 未套用 NSFW 负向", mode, scene.ID)
				}
				if len([]rune(entry.Positive)) > seriesMaxLength {
					t.Errorf("%s 池场景 %s 产物超长 %d", mode, scene.ID, len([]rune(entry.Positive)))
				}
				matched := false
				for _, outfit := range nsfwOnly {
					if strings.Contains(entry.Positive, seriesTestBody(outfit.Text)) ||
						(outfit.WaistUp != "" && strings.Contains(entry.Positive, seriesTestBody(outfit.WaistUp))) {
						matched = true
						break
					}
				}
				if !matched {
					t.Errorf("%s 池场景 %s 产物未使用 NSFW 套装: %q", mode, scene.ID, entry.Positive)
				}
				if !seriesTestAnyContains(entry.Positive, pool.NSFWPoses[scene.ID]) {
					t.Errorf("%s 池场景 %s 产物未使用 NSFW 姿势", mode, scene.ID)
				}
				if !seriesTestAnyContains(entry.Positive, pool.NSFWExpressions) {
					t.Errorf("%s 池场景 %s 产物未使用 NSFW 表情", mode, scene.ID)
				}
				if !seriesTestAnyContains(entry.Positive, pool.NSFWPropLines) {
					t.Errorf("%s 池场景 %s 产物未带道具句", mode, scene.ID)
				}
			}
		}
	}
}

var seriesTestMaterials = []string{"lace", "mesh", "fishnet", "satin", "silk", "leather",
	"vinyl", "cotton", "nylon", "chiffon", "jersey", "knit", "crepe", "velvet", "twill",
	"linen", "microfiber", "lycra", "poplin", "patent", "denim", "wool"}

// seriesTestDupWord 抓相邻重复词（"lace lace"、"her her"）。
func seriesTestDupWord(text string) string {
	fields := strings.Fields(strings.NewReplacer(",", " ", ".", " ").Replace(text))
	for i := 1; i < len(fields); i++ {
		if fields[i] == fields[i-1] {
			return fields[i] + " " + fields[i]
		}
	}
	return ""
}

// seriesTestMaterialDup 抓中间隔了别的词、但同一材质说了两遍的情况。
func seriesTestMaterialDup(text string) string {
	seen := map[string]bool{}
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return r == ' ' || r == ',' || r == '.' || r == '-'
	})
	for _, field := range fields {
		for _, material := range seriesTestMaterials {
			if field != material {
				continue
			}
			if seen[material] {
				return material
			}
			seen[material] = true
		}
	}
	return ""
}

func seriesTestAnyContains(text string, items []string) bool {
	for _, item := range items {
		if item != "" && strings.Contains(text, item) {
			return true
		}
	}
	return false
}

// NSFW 关闭了就不该凭空冒出裸露词汇，等级校验也要挡住包裹档。
func TestSeriesNSFWGuards(t *testing.T) {
	pool, err := loadSeriesPool()
	if err != nil {
		t.Fatalf("读取 anime 池失败: %v", err)
	}
	look := pool.Looks[0]
	base := seriesRequest{
		Kind: look.Kind, LookID: look.ID, SceneID: look.Scenes[0],
		BodyID: pool.Bodies[0].ID, FaceID: "random", Count: 1,
	}

	packed := base
	packed.NSFW, packed.ClothingLevel = true, "包"
	if _, err := pool.generate(packed, ""); err == nil {
		t.Errorf("NSFW 下包裹档应当被拒绝")
	}

	orphan := base
	orphan.NSFW, orphan.ClothingLevel, orphan.PoseSource = false, "露", "nsfw"
	if _, err := pool.generate(orphan, ""); err == nil {
		t.Errorf("未开 NSFW 却指定 NSFW 姿势应当被拒绝")
	}

	pg := base
	pg.NSFW, pg.ClothingLevel = false, "露"
	result, err := pool.generate(pg, "")
	if err != nil {
		t.Fatalf("常规生成失败: %v", err)
	}
	for _, entry := range result.Entries {
		if seriesTestAnyContains(entry.Positive, pool.NSFWPropLines) {
			t.Errorf("常规生成混入了 NSFW 道具句: %q", entry.Positive)
		}
	}

	// 姿势来源选「普通」时即使开了 NSFW 也要用场景自带姿势池。
	normalPose := base
	normalPose.NSFW, normalPose.ClothingLevel, normalPose.PoseSource, normalPose.Count = true, "露", "normal", 4
	result, err = pool.generate(normalPose, "")
	if err != nil {
		t.Fatalf("NSFW + 普通姿势生成失败: %v", err)
	}
	for _, entry := range result.Entries {
		if seriesTestAnyContains(entry.Positive, pool.NSFWPoses[look.Scenes[0]]) {
			t.Errorf("姿势来源为普通时仍取用了 NSFW 姿势: %q", entry.Positive)
		}
	}
}
