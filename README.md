# semiotics

semiotics is an application for easily publishing markdown notes in a self hosted fashion. 

Once set up, simply push your obsidian or markdown repo and your site's contents are automatically updated. 

## High level workflow
- create a git repo with your notes and establish an ssh key if needed. 
- pull the semiotics docker image and set your variables
    - domain
    - port mapping
    - git repo url
    - path to home page note
    - path to theme files