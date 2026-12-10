package launcher

import "fmt"

const DefaultWallpaper = "mojang-java"

// Wallpaper describes checked-in, original wallpapers released by Mojang for
// Minecraft. The 1920×1080 Java Edition artwork is supplemented with other
// official Minecraft titles; no panorama screenshots are generated or restyled.
type Wallpaper struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Thumbnail string `json:"thumbnail"`
}

var availableWallpapers = []Wallpaper{
	{ID: "mojang-java", Name: "Minecraft Java Edition", Path: "minecraft-java-wallpaper.png", Thumbnail: "minecraft-java-wallpaper.png"},
	{ID: "mojang-adventure", Name: "Adventure", Path: "minecraft-adventure-wallpaper.png", Thumbnail: "minecraft-adventure-wallpaper.png"},
	{ID: "mojang-island", Name: "Island", Path: "minecraft-island-wallpaper.png", Thumbnail: "minecraft-island-wallpaper.png"},
	{ID: "mojang-buzzybees", Name: "Buzzy Bees", Path: "minecraft-buzzybees-wallpaper.png", Thumbnail: "minecraft-buzzybees-wallpaper.png"},
	{ID: "mojang-bedrock", Name: "Bedrock Edition", Path: "minecraft-bedrock-wallpaper.png", Thumbnail: "minecraft-bedrock-wallpaper.png"},
}

func ListWallpapers() []Wallpaper { return append([]Wallpaper{}, availableWallpapers...) }

func wallpaperExists(id string) bool {
	for _, wallpaper := range availableWallpapers {
		if wallpaper.ID == id {
			return true
		}
	}
	return false
}
func validateWallpaper(id string) error {
	if !wallpaperExists(id) {
		return fmt.Errorf("unknown wallpaper %q", id)
	}
	return nil
}
