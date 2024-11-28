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

	latestVersion, err := getLatestVersion(repo)
	if err != nil {
		log.Fatalf("Failed to get the latest version: %v", err)
	}

	if latestVersion == nil {
		latestVersion, err = semver.NewVersion("0.0.0")
		if err != nil {
			log.Fatalf("Failed to parse the latest version: %v", err)
		}
	}

	nextVersion := &semver.Version{}
	*nextVersion = *latestVersion

	v := nextVersion.IncMinor()
	nextVersion = &v
	if headRef.Name().Short() != *mainBranch {
		latestPrerelease, err := getLatestPrerelease(repo, latestVersion)
		if err != nil {
			log.Fatalf("Failed to get the latest prerelease: %v", err)
		}
		if latestPrerelease == nil {
			v, err := nextVersion.SetPrerelease("beta.0")
			if err != nil {
				log.Fatalf("Failed to set the prerelease: %v", err)
			}
			nextVersion = &v
		} else {
			currentPrereleaseNumber, err := strconv.Atoi(strings.TrimPrefix(latestPrerelease.Prerelease(), "beta."))
			if err != nil {
				log.Fatalf("Failed to parse the current prerelease number: %v", err)
			}

			v, err := nextVersion.SetPrerelease("beta." + strconv.Itoa(currentPrereleaseNumber+1))
			if err != nil {
				log.Fatalf("Failed to set the prerelease: %v", err)
			}
			nextVersion = &v
		}
	}

	log.Printf("Latest version: %s", latestVersion)
	log.Printf("Next version: %s", nextVersion)

	fmt.Fprintln(outputFile, "tag="+nextVersion.Original())
	fmt.Fprintln(outputFile, "previous_tag="+latestVersion.Original())

	if *dryRun {
		log.Printf("Dry run: exiting")
		return
	}

	// Create a new tag
	tagName := nextVersion.String()
	if *withV {
		tagName = "v" + tagName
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

func getLatestVersion(repo *git.Repository) (*semver.Version, error) {
	iter, err := repo.Tags()
	if err != nil {
		return nil, err
	}

	versions := semver.Collection{}
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		version, err := semver.NewVersion(ref.Name().Short())
		if err != nil {
			log.Printf("Failed to parse tag %s: %v. Ignoring.", ref.Name().Short(), err)
			return err
		}

		versions = append(versions, version)
		return nil
	})
	if err != nil {
		return nil, err
	}

	if len(versions) == 0 {
		return nil, nil
	}

	sort.Sort(versions)

	log.Printf("Versions(sorted):")
	for _, v := range versions {
		log.Printf("Version: %s", v.Original())
	}

	return versions[len(versions)-1], nil
}

func getLatestPrerelease(repo *git.Repository, version *semver.Version) (*semver.Version, error) {
	iter, err := repo.Tags()
	if err != nil {
		return nil, err
	}

	var latestPrerelease *semver.Version
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		tagVersion, err := semver.NewVersion(ref.Name().Short())
		if err != nil {
			log.Printf("Failed to parse tag %s: %v. Ignoring.", ref.Name().Short(), err)
			return err
		}

		if tagVersion.Major() == version.Major() && tagVersion.Minor() == version.Minor() && tagVersion.Prerelease() != "" {

			if latestPrerelease == nil {
				latestPrerelease = tagVersion
				return nil
			}

			if tagVersion.GreaterThan(latestPrerelease) {
				latestPrerelease = tagVersion
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return latestPrerelease, nil
}
