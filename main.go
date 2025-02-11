package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
)

func main() {
	dryRun := flag.Bool("dry-run", false, "dry run")
	mainBranch := flag.String("main-branch", "main", "main branch")
	withV := flag.Bool("with-v", false, "with v")
	flag.Parse()

	githubToken := os.Getenv("GITHUB_TOKEN")
	if githubToken == "" {
		log.Fatalf("GITHUB_TOKEN is not set")
	}
	gitAuth := &http.BasicAuth{
		Username: "github",
		Password: githubToken,
	}

	outputFile, err := os.OpenFile(os.Getenv("GITHUB_OUTPUT"), os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		log.Fatalf("Failed to open output file: %v", err)
	}

	// Open the local git repository
	repo, err := git.PlainOpen(".") // Adjust the path as necessary
	if err != nil {
		log.Fatalf("Failed to open repository: %v", err)
	}

	// Get the HEAD reference to tag the current commit
	headRef, err := repo.Head()
	if err != nil {
		log.Fatalf("Failed to get HEAD reference: %v", err)
	}
	log.Printf("HEAD reference hash: %s", headRef.Hash())
	log.Printf("HEAD reference name: %s", headRef.Name().Short())

	err = repo.Fetch(&git.FetchOptions{
		RefSpecs: []config.RefSpec{"refs/tags/*:refs/tags/*"},
		Auth:     gitAuth,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		log.Fatalf("Failed to fetch tags: %v", err)
	}

	semverTags, err := getSemverTags(repo)
	if err != nil {
		log.Fatalf("failed to get semver tags: %v", err)
	}

	isMainBranch := headRef.Name().Short() == *mainBranch
	if isMainBranch {
		log.Printf("Detected non-main branch '%s', creating a prerelease tag", headRef.Name().Short())
	}
	nextVersion, latestVersion, latestMinorVersion, err := findVersions(semverTags, !isMainBranch)
	if err != nil {
		log.Fatalf("failed to find versions: %v", err)
	}

	// Create a new tag
	tagName := nextVersion.String()
	if *withV {
		tagName = "v" + tagName
	}

	log.Printf("Latest version: %s", latestVersion)
	log.Printf("Latest minor version: %s", latestMinorVersion)
	log.Printf("Next version: %s", tagName)

	fmt.Fprintln(outputFile, "tag="+tagName)
	if latestVersion != nil {
		fmt.Fprintln(outputFile, "latest_tag="+latestVersion.Original())
	}
	if latestMinorVersion != nil {
		fmt.Fprintln(outputFile, "latest_minor_tag="+latestMinorVersion.Original())
	}

	if *dryRun {
		log.Printf("Dry run: exiting")
		return
	}

	tag := plumbing.NewHashReference(plumbing.ReferenceName("refs/tags/"+tagName), headRef.Hash())
	if err = repo.Storer.SetReference(tag); err != nil {
		log.Fatalf("Failed to create tag: %v", err)
	}
	log.Printf("Created new tag: %s\n", tagName)

	err = repo.Push(&git.PushOptions{
		RefSpecs: []config.RefSpec{
			config.RefSpec("refs/tags/" + tagName + ":refs/tags/" + tagName),
		},
		Auth: gitAuth,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		log.Fatalf("failed to push tag to remote: %v", err)
	}
}

type TagSource interface {
	Tags() (storer.ReferenceIter, error)
}

func getSemverTags(repo TagSource) (semver.Collection, error) {
	iter, err := repo.Tags()
	if err != nil {
		return nil, err
	}

	versions := semver.Collection{}
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		version, err := semver.NewVersion(ref.Name().Short())
		if err != nil {
			log.Printf("Failed to parse tag %s: %v. Ignoring.", ref.Name().Short(), err)
			return nil
		}

		versions = append(versions, version)
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Sort(versions)

	log.Printf("Found semver tags(sorted):")
	for _, v := range versions {
		log.Printf("Version: %s", v.Original())
	}

	return versions, nil
}

func findVersions(existingVersions semver.Collection, prerelease bool) (nextVersion, latestVersion, latestMinorVersion *semver.Version, err error) {
	if len(existingVersions) == 0 {
		if prerelease {
			return semver.MustParse("0.0.0-beta.0"), nil, nil, nil
		}
		return semver.MustParse("0.0.0"), nil, nil, nil
	}

	// Get latest minor version that is not a prerelease
	for i := len(existingVersions) - 1; i >= 0; i-- {
		if existingVersions[i].Prerelease() == "" {
			latestMinorVersion = existingVersions[i]
			break
		}
	}

	nextVersion, err = getNextVersion(latestMinorVersion, existingVersions, prerelease)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to get the next version: %w", err)
	}

	return nextVersion, existingVersions[len(existingVersions)-1], latestMinorVersion, nil
}

func getLatestPrereleaseForVersion(tags semver.Collection, version *semver.Version) (*semver.Version, error) {
	var versions semver.Collection
	for _, v := range tags {
		if v.Major() == version.Major() && v.Minor() == version.Minor() {
			versions = append(versions, v)
		}
	}

	if len(versions) == 0 {
		return nil, nil
	}

	sort.Sort(versions)

	return versions[len(versions)-1], nil
}

func getNextVersion(latestMinorVersion *semver.Version, tags semver.Collection, prerelease bool) (*semver.Version, error) {
	var nextMinorVersion *semver.Version
	if latestMinorVersion == nil {
		nextMinorVersion = semver.MustParse("0.0.0")
	} else {
		v := semver.MustParse(latestMinorVersion.String()).IncMinor()
		nextMinorVersion = &v
	}

	if prerelease {
		latestPrerelease, err := getLatestPrereleaseForVersion(tags, nextMinorVersion)
		if err != nil {
			return nil, fmt.Errorf("failed to get the latest prerelease: %w", err)
		}
		if latestPrerelease == nil {
			v, err := nextMinorVersion.SetPrerelease("beta.0")
			if err != nil {
				return nil, fmt.Errorf("failed to set the prerelease: %w", err)
			}
			nextMinorVersion = &v
		} else {
			currentPrereleaseNumber, err := strconv.Atoi(strings.TrimPrefix(latestPrerelease.Prerelease(), "beta."))
			if err != nil {
				return nil, fmt.Errorf("failed to parse the current prerelease number: %w", err)
			}

			v, err := nextMinorVersion.SetPrerelease("beta." + strconv.Itoa(currentPrereleaseNumber+1))
			if err != nil {
				return nil, fmt.Errorf("failed to set the prerelease: %w", err)
			}
			nextMinorVersion = &v
		}
	}

	return nextMinorVersion, nil
}
