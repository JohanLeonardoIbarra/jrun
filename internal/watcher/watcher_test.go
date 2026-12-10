package watcher

import "testing"

func TestFileAndDirFilters(t *testing.T) {
	if !IsIgnoredDir("build") || !IsIgnoredDir("target") || !IsIgnoredDir(".jrun") {
		t.Error("expected build, target, .jrun to be ignored")
	}
	if IsIgnoredDir("src") {
		t.Error("src should not be ignored")
	}

	if !IsBuildFile("/proj/build.gradle.kts") || !IsBuildFile("/proj/.sdkmanrc") {
		t.Error("expected build.gradle.kts and .sdkmanrc to be build files")
	}
	if IsBuildFile("/proj/src/main/java/App.java") {
		t.Error("App.java is not a build file")
	}

	if !IsRelevantFile("/proj/src/main/java/App.java") || !IsRelevantFile("/proj/src/main/resources/application.yml") {
		t.Error("expected .java and .yml to be relevant")
	}
	if IsRelevantFile("/proj/README.md") {
		t.Error("README.md should not trigger compile")
	}
}
