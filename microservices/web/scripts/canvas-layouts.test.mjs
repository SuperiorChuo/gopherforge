import test from 'node:test'
import assert from 'node:assert/strict'
import {
  collectCollapsibleIds,
  findTreeMatchesWithAncestors,
  layoutHybridOrgTree,
} from '../src/components/canvas/layouts/hybridOrgLayout.ts'
import { layoutLayeredFlow } from '../src/components/canvas/layouts/layeredFlowLayout.ts'
import { buildOrgHybridTree } from '../src/pages/system/department/org-chart/orgChartMeta.ts'

test('hybridOrgLayout lays out top branches horizontally and leaf groups on left-spine vertically', () => {
  const tree = [
    {
      id: 'root',
      nodeType: 'dept',
      width: 160,
      height: 54,
      childrenLayout: 'horizontal',
      searchText: '藏品平台部',
      data: { label: '藏品平台部' },
      children: [
        {
          id: 'ops',
          nodeType: 'dept',
          width: 140,
          height: 50,
          childrenLayout: 'vertical-spine',
          searchText: '运营组',
          data: { label: '运营组' },
          children: [
            { id: 'u1', nodeType: 'person', width: 120, height: 42, searchText: '薛聪 P1', data: { name: '薛聪' } },
            { id: 'u2', nodeType: 'person', width: 120, height: 42, searchText: '姬圣伟 P1', data: { name: '姬圣伟' } },
          ],
        },
        {
          id: 'design',
          nodeType: 'dept',
          width: 140,
          height: 50,
          childrenLayout: 'horizontal',
          searchText: '设计组',
          data: { label: '设计组' },
          children: [
            {
              id: 'fn-3d',
              nodeType: 'function',
              width: 124,
              height: 34,
              childrenLayout: 'vertical-spine',
              searchText: '三维模型',
              data: { label: '三维模型' },
              children: [
                { id: 'u3', nodeType: 'person', width: 120, height: 42, searchText: '郑翔 P4', data: { name: '郑翔' } },
              ],
            },
            {
              id: 'fn-2d',
              nodeType: 'function',
              width: 124,
              height: 34,
              childrenLayout: 'vertical-spine',
              searchText: '平面设计',
              data: { label: '平面设计' },
              children: [
                { id: 'u4', nodeType: 'person', width: 120, height: 42, searchText: '胡月 P2', data: { name: '胡月' } },
              ],
            },
          ],
        },
      ],
    },
  ]

  const res = layoutHybridOrgTree(tree)
  const byId = new Map(res.nodes.map((n) => [n.id, n]))

  // 运营组 与 设计组 在同一水平层级，运营组在左、设计组在右
  assert.equal(byId.get('ops').position.y, byId.get('design').position.y)
  assert.ok(byId.get('design').position.x > byId.get('ops').position.x)

  // 运营组下的 薛聪/姬圣伟 沿左垂线纵排（同 X 缩进，u2 在 u1 下方）
  assert.equal(byId.get('u1').position.x, byId.get('u2').position.x)
  assert.ok(byId.get('u1').position.x > byId.get('ops').position.x)
  assert.ok(byId.get('u2').position.y > byId.get('u1').position.y)

  // 设计组下的 三维模型/平面设计 横排，连线为 top-down 且共享 busY
  const designEdges = res.edges.filter((e) => e.source === 'design')
  assert.equal(designEdges.length, 2)
  assert.equal(designEdges[0].data.edgeKind, 'top-down')
  assert.equal(designEdges[0].data.busY, designEdges[1].data.busY)

  // 运营组下的成员边为 left-spine
  const opsEdges = res.edges.filter((e) => e.source === 'ops')
  assert.equal(opsEdges.length, 2)
  assert.equal(opsEdges[0].data.edgeKind, 'left-spine')
  assert.equal(opsEdges[0].sourceHandle, 'bottom-left')
  assert.equal(opsEdges[0].targetHandle, 'left')

  // 折叠与祖先搜索
  const collapsed = layoutHybridOrgTree(tree, { collapsedIds: new Set(['design']) })
  assert.equal(collapsed.nodes.some((n) => n.id === 'u4'), false)
  const collapsedDesign = collapsed.nodes.find((n) => n.id === 'design')
  assert.equal(collapsedDesign.data.__layout.collapsed, true)
  assert.equal(collapsedDesign.data.__layout.hiddenDescendantCount, 4)

  const matches = findTreeMatchesWithAncestors(tree, '胡月')
  assert.deepEqual(matches.matchedIds, ['u4'])
  assert.deepEqual(matches.ancestorIds, ['root', 'design', 'fn-2d'])

  assert.deepEqual(collectCollapsibleIds(tree), ['root', 'ops', 'design', 'fn-3d', 'fn-2d'])
})

test('layoutLayeredFlow handles cyclic IVR back-loops safely and aligns columns left to right', () => {
  const nodes = [
    { id: 'main', nodeType: 'ivr', width: 200, height: 70, data: {} },
    { id: 'sub', nodeType: 'ivr', width: 200, height: 70, data: {} },
    { id: 'ext', nodeType: 'leaf', width: 160, height: 56, data: {} },
  ]
  const edges = [
    { id: 'e1', source: 'main', target: 'sub', label: '按 1' },
    { id: 'e2', source: 'sub', target: 'ext', label: '按 2' },
    { id: 'e3', source: 'sub', target: 'main', label: '按 0 返回' },
  ]

  const res = layoutLayeredFlow(nodes, edges)
  const byId = new Map(res.nodes.map((n) => [n.id, n]))
  assert.equal(byId.get('main').layer, 0)
  assert.equal(byId.get('sub').layer, 1)
  assert.equal(byId.get('ext').layer, 2)
  assert.ok(byId.get('sub').position.x > byId.get('main').position.x)
  assert.ok(byId.get('ext').position.x > byId.get('sub').position.x)

  const backEdge = res.edges.find((e) => e.id === 'e3')
  assert.equal(backEdge.data.edgeKind, 'back-loop')
  assert.equal(backEdge.data.variant, 'dashed')
})

test('buildOrgHybridTree generates executive, leader slot, multi-post pink groups, dotted edge and HC cards', () => {
  const sampleTree = [
    {
      id: 1,
      name: '杜宝珠M3',
      code: 'exec',
      parent_id: 0,
      node_type: 'executive',
      leader_user_id: 10,
      sort: 0,
      status: 1,
      leader_member: {
        user_id: 10,
        username: 'dubaozhu',
        nickname: '杜宝珠',
        job_level: 'M3',
        employment_status: 'active',
        org_tags: [],
        status: 1,
        primary_post_id: 0,
        relation_type: 'primary',
        primary_department_id: 1,
        is_leader: true,
        sort: 0,
      },
      members: [],
      headcounts: [],
      direct_count: 1,
      total_count: 4,
      dotted_count: 0,
      open_hc_count: 1,
      offered_hc_count: 0,
      children: [
        {
          id: 2,
          name: '设计组',
          code: 'design',
          parent_id: 1,
          node_type: 'team',
          sort: 1,
          status: 1,
          members: [
            {
              user_id: 21,
              username: 'zhengxiang',
              nickname: '郑翔',
              job_level: 'P4',
              employment_status: 'active',
              org_tags: [],
              status: 1,
              primary_post_id: 1,
              primary_post_name: '三维模型',
              relation_type: 'primary',
              primary_department_id: 2,
              is_leader: false,
              sort: 0,
            },
            {
              user_id: 22,
              username: 'huyue',
              nickname: '胡月',
              job_level: 'P2',
              employment_status: 'probation',
              org_tags: ['star'],
              status: 1,
              primary_post_id: 2,
              primary_post_name: '平面设计',
              relation_type: 'primary',
              primary_department_id: 2,
              is_leader: false,
              sort: 1,
            },
          ],
          headcounts: [
            {
              id: 90,
              department_id: 2,
              post_id: 2,
              post_name: '平面设计',
              title: '视觉设计师',
              job_level: 'P2',
              status: 'open',
              sort: 0,
            },
          ],
          direct_count: 2,
          total_count: 2,
          dotted_count: 0,
          open_hc_count: 1,
          offered_hc_count: 0,
          children: [],
        },
        {
          id: 3,
          name: '元宇宙工作组',
          code: 'meta',
          parent_id: 1,
          node_type: 'virtual_group',
          sort: 2,
          status: 1,
          members: [
            {
              user_id: 31,
              username: 'liuyue',
              nickname: '刘跃',
              job_level: 'P2',
              employment_status: 'active',
              org_tags: [],
              status: 1,
              primary_post_id: 0,
              relation_type: 'dotted',
              primary_department_id: 9,
              primary_department_name: '数科组',
              is_leader: false,
              sort: 0,
            },
          ],
          headcounts: [],
          direct_count: 0,
          total_count: 0,
          dotted_count: 1,
          open_hc_count: 0,
          offered_hc_count: 0,
          children: [],
        },
      ],
    },
  ]

  const tree = buildOrgHybridTree(sampleTree, {
    showMembers: true,
    groupByPost: true,
    separateLeaderCard: true,
    showHeadcounts: true,
    showDotted: true,
    legendFilter: 'all',
  })

  assert.equal(tree[0].nodeType, 'orgPerson')
  assert.equal(tree[0].data.roleVariant, 'executive')
  const designNode = tree[0].children[0]
  assert.equal(designNode.childrenLayout, 'horizontal')
  assert.equal(designNode.children.length, 2)
  assert.equal(designNode.children[0].nodeType, 'orgFunction')
  assert.equal(designNode.children[1].children.some((c) => c.nodeType === 'orgHeadcount'), true)

  const metaNode = tree[0].children[1]
  assert.equal(metaNode.childrenLayout, 'vertical-spine')
  assert.equal(metaNode.children[0].edgeVariant, 'dashed')
})
