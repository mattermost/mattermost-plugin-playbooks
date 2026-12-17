// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

import React, {ReactNode} from 'react';

import {
    Checklist,
    ChecklistItem,
    DraftPlaybookWithChecklist,
    emptyPlaybook,
    newChecklistItem,
} from 'src/types/playbook';

import MattermostLogo from 'src/components/assets/mattermost_logo_svg';
import ClipboardChecklist from 'src/components/assets/illustrations/clipboard_checklist_svg';
import ProductRelease from 'src/components/assets/illustrations/product_release_svg';
import BugBash from 'src/components/assets/illustrations/bug_bash_svg';
import LearnPlaybooks from 'src/components/assets/illustrations/learn_playbooks_svg';
import IncidentResolutionSvg from 'src/components/assets/illustrations/incident_resolution_svg';
import FeatureLifecycle from 'src/components/assets/illustrations/feature_lifecycle_svg';
import CustomerOnboarding from 'src/components/assets/illustrations/customer_onboarding_svg';
import EmployeeOnboarding from 'src/components/assets/illustrations/employee_onboarding_svg';

// Shared with the server so AI agents can create playbooks from the same templates.
// eslint-disable-next-line no-relative-import-paths/no-relative-import-paths
import presetTemplatesData from '../../../../server/playbooktemplates/preset_templates.json';

export interface PresetTemplate {
    label?: string;
    labelColor?: string;
    title: string;
    description?: string;

    author?: ReactNode;
    icon: ReactNode;
    color?: string;
    template: DraftPlaybookWithChecklist;
}

interface PresetTemplateData {
    id: string;
    title: string;
    description?: string;
    playbook: Partial<Omit<DraftPlaybookWithChecklist, 'checklists'>> & {
        checklists: (Omit<Checklist, 'items'> & {items: Partial<ChecklistItem>[]})[];
    };
}

type TemplateCard = Pick<PresetTemplate, 'label' | 'labelColor' | 'author' | 'icon' | 'color'>;

const cards: Record<string, TemplateCard> = {
    blank: {icon: <ClipboardChecklist/>, color: '#FFBC1F14'},
    product_release: {icon: <ProductRelease/>, color: '#C4313314', author: <MattermostLogo/>},
    incident_resolution: {icon: <IncidentResolutionSvg/>, color: '#33997014', author: <MattermostLogo/>},
    customer_onboarding: {icon: <CustomerOnboarding/>, color: '#3C507A14', author: <MattermostLogo/>},
    employee_onboarding: {icon: <EmployeeOnboarding/>, color: '#FFBC1F14', author: <MattermostLogo/>},
    feature_lifecycle: {icon: <FeatureLifecycle/>, color: '#62697E14', author: <MattermostLogo/>},
    bug_bash: {icon: <BugBash/>, color: '#7A560014', author: <MattermostLogo/>},
    learn_how_to_use_playbooks: {
        label: 'Recommended For Beginners',
        labelColor: '#E5AA1F29-#A37200',
        icon: <LearnPlaybooks/>,
        color: '#FFBC1F14',
        author: <MattermostLogo/>,
    },
};

const toPresetTemplate = ({id, title, description, playbook}: PresetTemplateData): PresetTemplate => {
    const template: DraftPlaybookWithChecklist = {
        ...emptyPlaybook(),
        ...playbook,
        checklists: playbook.checklists.map((checklist) => ({
            ...checklist,
            items: checklist.items.map((item) => ({...newChecklistItem(), ...item})),
        })),
    };
    return {
        ...cards[id],
        title,
        description,
        template: {
            ...template,
            num_stages: template.checklists.length,
            num_actions:
                1 + // Channel creation is hard-coded
                (template.message_on_join_enabled ? 1 : 0) +
                (template.signal_any_keywords_enabled ? 1 : 0) +
                (template.run_summary_template_enabled ? 1 : 0),
        },
    };
};

export const PresetTemplates: PresetTemplate[] = (presetTemplatesData as PresetTemplateData[]).map(toPresetTemplate);

export default PresetTemplates;
