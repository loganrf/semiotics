# semiotics

semiotics is an application for easily publishing markdown notes in a self hosted fashion. 

Once set up, simply push your obsidian or markdown repo and your site's contents are automatically updated. 

## High level workflow
- create a git repo with your notes and establish an ssh key if needed. 
- pull the semiotics docker image and set your variables
    - domain (`SEMIOTICS_DOMAIN`)
    - port mapping (`-p <host port>:8080`)
    - git repo url (`SEMIOTICS_REPO_URL`)
    - path to home page note (`SEMIOTICS_HOME_NOTE`)
    - path to theme files (`SEMIOTICS_THEME_PATH`)

## Specification

The full specification is in [SPEC.md](SPEC.md). Section 22 of the specification lists the decisions to confirm before implementation starts.