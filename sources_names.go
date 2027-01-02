package main

import "slices"

// mergeSourcePrompts keeps queue chains first, then appends by-name chains in
// source order. A run name may change to avoid a queue clash; File never does.
func mergeSourcePrompts(queued, named []prompt) []prompt {
	usedNames, usedChains := map[string]bool{}, map[string]bool{}
	for _, item := range queued {
		usedNames[foldedName(item.Name)], usedChains[item.Chain] = true, true
	}
	chainMap := map[string]string{}
	for i := range named {
		item := &named[i]
		chain, decided := chainMap[item.Chain]
		if !decided {
			chain = item.Chain
			if usedChains[chain] {
				chain = queueNewChain(&queueState{Chains: mapKeysInOrder(usedChains)})
			}
			chainMap[item.Chain], usedChains[chain] = chain, true
		}
		item.Chain = chain
		item.Name = freePromptName(item.Name, usedNames)
		usedNames[foldedName(item.Name)] = true
	}
	named = byNamePrompts(named)
	return append(slices.Clone(queued), named...)
}
